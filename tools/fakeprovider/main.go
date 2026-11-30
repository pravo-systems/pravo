// Command fakeprovider is a provider for trying pravo discoveries without a
// cloud. It speaks the plugin protocol, version 6, as a provider binary does, and
// has two resource types that are also list resource types, so a specification can
// declare a discovery of them:
//
//	go build -o terraform-provider-demo ./tools/fakeprovider
//
//	import demo "pravo.dev/providers/demo/demo"
//
//	$demo: demo.#Provider & {$path: "./terraform-provider-demo"}
//	servers: $demo.#Discovery.demo_server & {region: "eu"}
//
// demo_server is named by an id, with an optional region. demo_bucket is named by
// an identity of several attributes and no id: an account_id, a bucket and a region,
// and can only be imported by that identity, as a bucket of a cloud is.
//
// A provider whose token is not known when it is configured, such as one that reads the id
// of a resource the plan creates, answers every plan and read that it cannot answer yet, as
// a provider that allows deferral does for a cluster that does not exist yet.
//
// demo_account is not a list type. It has a write-only password and an ordinary
// password_version, as a provider with a password_wo and a password_wo_version has: the
// provider reads the password from the configuration and keeps none. It is for trying
// what a run hands to a provider. What the provider receives is appended to the file
// "received" of FAKEPROVIDER_DIR, one line each: "token=VALUE" for the token of the
// provider's configuration and "account NAME version=V password=VALUE" for an apply.
//
// The objects that exist are kept in the directory that FAKEPROVIDER_DIR names, in
// catalog.json, a list of {"id", "name", "region"} and, for a bucket, "type":
// "demo_bucket". Applying a demo_server adds an object to it. The file "fail", when it exists, makes a list fail with its
// contents, and every list adds a line to "calls". FAKEPROVIDER_APPLY_MS makes an apply
// take time, and FAKEPROVIDER_FAIL, a list of names, makes their applies fail. Without the variable the
// provider keeps its objects in memory, for as long as it runs.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6/tf6server"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func main() {
	err := tf6server.Serve("registry.opentofu.org/demo/demo", func() tfprotov6.ProviderServer {
		return &provider{dir: os.Getenv("FAKEPROVIDER_DIR")}
	})
	if err != nil {
		log.Fatal(err)
	}
}

type object struct {
	// Type is the resource type of the object: demo_server when it is empty.
	Type   string `json:"type,omitempty"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Region string `json:"region"`
}

func (o object) typeName() string {
	if o.Type == "" {
		return "demo_server"
	}
	return o.Type
}

const accountID = "000000000000"

// provider implements the RPCs that pravo calls. The others are nil.
type provider struct {
	tfprotov6.ProviderServer

	dir string
	mu  sync.Mutex
	mem []object
	// deferring is set when the provider was configured with a token that is not known,
	// by a client that allows deferral.
	deferring bool
}

// deferred is the answer of a provider that cannot plan or read yet.
func (p *provider) deferred() *tfprotov6.Deferred {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.deferring {
		return nil
	}
	return &tfprotov6.Deferred{Reason: tfprotov6.DeferredReasonProviderConfigUnknown}
}

var (
	serverType         = tftypes.Object{AttributeTypes: map[string]tftypes.Type{"id": tftypes.String, "name": tftypes.String, "size": tftypes.String, "secret": tftypes.String}}
	accountType        = tftypes.Object{AttributeTypes: map[string]tftypes.Type{"id": tftypes.String, "name": tftypes.String, "password": tftypes.String, "password_version": tftypes.String}}
	bucketType         = tftypes.Object{AttributeTypes: map[string]tftypes.Type{"id": tftypes.String, "bucket": tftypes.String}}
	listType           = tftypes.Object{AttributeTypes: map[string]tftypes.Type{"region": tftypes.String}}
	identityType       = tftypes.Object{AttributeTypes: map[string]tftypes.Type{"id": tftypes.String, "region": tftypes.String}}
	bucketIdentityType = tftypes.Object{AttributeTypes: map[string]tftypes.Type{"account_id": tftypes.String, "bucket": tftypes.String, "region": tftypes.String}}
)

// typeOf is the type of the state of a resource type, and nameAttr the attribute
// that names an object of it.
func typeOf(typ string) tftypes.Object {
	switch typ {
	case "demo_bucket":
		return bucketType
	case "demo_account":
		return accountType
	}
	return serverType
}

func nameAttr(typ string) string {
	if typ == "demo_bucket" {
		return "bucket"
	}
	return "name"
}

func attr(name string, required, optional, computed bool) *tfprotov6.SchemaAttribute {
	return &tfprotov6.SchemaAttribute{Name: name, Type: tftypes.String, Required: required, Optional: optional, Computed: computed}
}

func (p *provider) catalog() []object {
	if p.dir == "" {
		return slices.Clone(p.mem)
	}
	var objs []object
	if b, err := os.ReadFile(filepath.Join(p.dir, "catalog.json")); err == nil {
		_ = json.Unmarshal(b, &objs)
	}
	return objs
}

func (p *provider) setCatalog(objs []object) {
	if p.dir == "" {
		p.mem = objs
		return
	}
	b, _ := json.Marshal(objs)
	_ = os.WriteFile(filepath.Join(p.dir, "catalog.json"), b, 0o644)
}

func (p *provider) GetProviderSchema(context.Context, *tfprotov6.GetProviderSchemaRequest) (*tfprotov6.GetProviderSchemaResponse, error) {
	return &tfprotov6.GetProviderSchemaResponse{
		Provider: &tfprotov6.Schema{Block: &tfprotov6.SchemaBlock{Attributes: []*tfprotov6.SchemaAttribute{attr("token", false, true, false)}}},
		ResourceSchemas: map[string]*tfprotov6.Schema{"demo_server": {Block: &tfprotov6.SchemaBlock{Attributes: []*tfprotov6.SchemaAttribute{
			attr("id", false, false, true), attr("name", true, false, false), attr("size", false, true, false),
			{Name: "secret", Type: tftypes.String, Optional: true, Sensitive: true},
		}}}, "demo_bucket": {Block: &tfprotov6.SchemaBlock{Attributes: []*tfprotov6.SchemaAttribute{
			attr("id", false, false, true), attr("bucket", true, false, false),
		}}}, "demo_account": {Block: &tfprotov6.SchemaBlock{Attributes: []*tfprotov6.SchemaAttribute{
			attr("id", false, false, true), attr("name", true, false, false), attr("password_version", false, true, false),
			{Name: "password", Type: tftypes.String, Optional: true, WriteOnly: true},
		}}}},
		ListResourceSchemas: map[string]*tfprotov6.Schema{"demo_server": {Block: &tfprotov6.SchemaBlock{Attributes: []*tfprotov6.SchemaAttribute{
			{Name: "region", Type: tftypes.String, Optional: true, Description: "Only the servers of this region."},
		}}}, "demo_bucket": {Block: &tfprotov6.SchemaBlock{Attributes: []*tfprotov6.SchemaAttribute{
			{Name: "region", Type: tftypes.String, Optional: true, Description: "Only the buckets of this region."},
		}}}},
	}, nil
}

// GetResourceIdentitySchemas gives the identity of each type: what names an object
// of it for an import, and what a list gives for each object.
func (p *provider) GetResourceIdentitySchemas(context.Context, *tfprotov6.GetResourceIdentitySchemasRequest) (*tfprotov6.GetResourceIdentitySchemasResponse, error) {
	return &tfprotov6.GetResourceIdentitySchemasResponse{IdentitySchemas: map[string]*tfprotov6.ResourceIdentitySchema{
		"demo_server": {IdentityAttributes: []*tfprotov6.ResourceIdentitySchemaAttribute{
			{Name: "id", Type: tftypes.String, RequiredForImport: true},
			{Name: "region", Type: tftypes.String, OptionalForImport: true},
		}},
		"demo_bucket": {IdentityAttributes: []*tfprotov6.ResourceIdentitySchemaAttribute{
			{Name: "account_id", Type: tftypes.String, OptionalForImport: true},
			{Name: "bucket", Type: tftypes.String, RequiredForImport: true},
			{Name: "region", Type: tftypes.String, OptionalForImport: true},
		}},
	}}, nil
}

func (p *provider) ValidateProviderConfig(context.Context, *tfprotov6.ValidateProviderConfigRequest) (*tfprotov6.ValidateProviderConfigResponse, error) {
	return &tfprotov6.ValidateProviderConfigResponse{}, nil
}

func (p *provider) ConfigureProvider(_ context.Context, req *tfprotov6.ConfigureProviderRequest) (*tfprotov6.ConfigureProviderResponse, error) {
	if cfg, err := req.Config.Unmarshal(tftypes.Object{AttributeTypes: map[string]tftypes.Type{"token": tftypes.String}}); err == nil {
		var m map[string]tftypes.Value
		var token string
		if cfg.As(&m) == nil && !m["token"].IsKnown() {
			if req.ClientCapabilities == nil || !req.ClientCapabilities.DeferralAllowed {
				return &tfprotov6.ConfigureProviderResponse{Diagnostics: []*tfprotov6.Diagnostic{{Severity: tfprotov6.DiagnosticSeverityError, Summary: "the token is not known yet"}}}, nil
			}
			p.mu.Lock()
			p.deferring = true
			p.mu.Unlock()
			return &tfprotov6.ConfigureProviderResponse{}, nil
		}
		if cfg.As(&m) == nil && m["token"].As(&token) == nil && token != "" {
			p.received("token=%s", token)
		}
	}
	return &tfprotov6.ConfigureProviderResponse{}, nil
}

// received notes what the provider was given, in the file "received" of its directory.
func (p *provider) received(format string, args ...any) {
	if p.dir == "" {
		return
	}
	f, err := os.OpenFile(filepath.Join(p.dir, "received"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, format+"\n", args...)
}

func (p *provider) StopProvider(context.Context, *tfprotov6.StopProviderRequest) (*tfprotov6.StopProviderResponse, error) {
	return &tfprotov6.StopProviderResponse{}, nil
}

// ValidateResourceConfig refuses a size of "huge", as a provider refuses a value its
// schema cannot express, so that a test sees an error that only the provider finds.
func (p *provider) ValidateResourceConfig(_ context.Context, req *tfprotov6.ValidateResourceConfigRequest) (*tfprotov6.ValidateResourceConfigResponse, error) {
	if req.TypeName == "demo_server" {
		if cfg, err := req.Config.Unmarshal(serverType); err == nil && !cfg.IsNull() {
			var m map[string]tftypes.Value
			var size string
			if cfg.As(&m) == nil && m["size"].As(&size) == nil && size == "huge" {
				return &tfprotov6.ValidateResourceConfigResponse{Diagnostics: []*tfprotov6.Diagnostic{{
					Severity:  tfprotov6.DiagnosticSeverityError,
					Summary:   "Invalid Attribute Value",
					Detail:    "Attribute size value must be small or large, got: huge",
					Attribute: tftypes.NewAttributePath().WithAttributeName("size"),
				}}}, nil
			}
		}
	}
	return &tfprotov6.ValidateResourceConfigResponse{}, nil
}

func (p *provider) UpgradeResourceState(_ context.Context, req *tfprotov6.UpgradeResourceStateRequest) (*tfprotov6.UpgradeResourceStateResponse, error) {
	v, err := req.RawState.UnmarshalWithOpts(typeOf(req.TypeName), tfprotov6.UnmarshalOpts{})
	if err != nil {
		return nil, err
	}
	dv, err := tfprotov6.NewDynamicValue(typeOf(req.TypeName), v)
	return &tfprotov6.UpgradeResourceStateResponse{UpgradedState: &dv}, err
}

// ReadResource reports an object that is no longer in the catalog as gone, which is
// how a test makes a resource drift: it removes the object from catalog.json.
func (p *provider) ReadResource(_ context.Context, req *tfprotov6.ReadResourceRequest) (*tfprotov6.ReadResourceResponse, error) {
	if d := p.deferred(); d != nil {
		return &tfprotov6.ReadResourceResponse{Deferred: d}, nil
	}
	serverType := typeOf(req.TypeName)
	if cur, err := req.CurrentState.Unmarshal(serverType); err == nil && !cur.IsNull() {
		var m map[string]tftypes.Value
		var id string
		if cur.As(&m) == nil && m["id"].As(&id) == nil && id != "" {
			p.mu.Lock()
			objs := p.catalog()
			p.mu.Unlock()
			if len(objs) > 0 && !slices.ContainsFunc(objs, func(o object) bool { return o.ID == id }) {
				gone, err := tfprotov6.NewDynamicValue(serverType, tftypes.NewValue(serverType, nil))
				return &tfprotov6.ReadResourceResponse{NewState: &gone, Private: req.Private}, err
			}
		}
	}
	return p.readChanged(req)
}

// readChanged answers a read with the state it was given, changed as the file reads.json of
// the provider's directory says: {"<name>": {"<attribute>": "<value>"}} makes a read of the
// object of that name find the attribute with that value, as a provider does that computes
// a value anew, or as someone who changed the object outside pravo.
func (p *provider) readChanged(req *tfprotov6.ReadResourceRequest) (*tfprotov6.ReadResourceResponse, error) {
	same := &tfprotov6.ReadResourceResponse{NewState: req.CurrentState, Private: req.Private}
	if p.dir == "" {
		return same, nil
	}
	b, err := os.ReadFile(filepath.Join(p.dir, "reads.json"))
	if err != nil {
		return same, nil
	}
	var changes map[string]map[string]string
	if json.Unmarshal(b, &changes) != nil {
		return same, nil
	}
	typ := typeOf(req.TypeName)
	cur, err := req.CurrentState.Unmarshal(typ)
	if err != nil || cur.IsNull() {
		return same, nil
	}
	var m map[string]tftypes.Value
	var name string
	if cur.As(&m) != nil || m[nameAttr(req.TypeName)].As(&name) != nil || len(changes[name]) == 0 {
		return same, nil
	}
	for k, v := range changes[name] {
		m[k] = tftypes.NewValue(tftypes.String, v)
	}
	dv, err := tfprotov6.NewDynamicValue(typ, tftypes.NewValue(typ, m))
	return &tfprotov6.ReadResourceResponse{NewState: &dv, Private: req.Private}, err
}

func (p *provider) PlanResourceChange(_ context.Context, req *tfprotov6.PlanResourceChangeRequest) (*tfprotov6.PlanResourceChangeResponse, error) {
	if d := p.deferred(); d != nil {
		return &tfprotov6.PlanResourceChangeResponse{Deferred: d}, nil
	}
	serverType := typeOf(req.TypeName)
	proposed, err := req.ProposedNewState.Unmarshal(serverType)
	if err != nil {
		return nil, err
	}
	if proposed.IsNull() {
		return &tfprotov6.PlanResourceChangeResponse{PlannedState: req.ProposedNewState}, nil
	}
	var m map[string]tftypes.Value
	if err := proposed.As(&m); err != nil {
		return nil, err
	}
	prior, _ := req.PriorState.Unmarshal(serverType)
	if prior.IsNull() {
		m["id"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	} else {
		var pm map[string]tftypes.Value
		_ = prior.As(&pm)
		m["id"] = pm["id"]
	}
	if _, ok := m["password"]; ok {
		m["password"] = tftypes.NewValue(tftypes.String, nil) // a write-only attribute is not planned
	}
	dv, err := tfprotov6.NewDynamicValue(serverType, tftypes.NewValue(serverType, m))
	return &tfprotov6.PlanResourceChangeResponse{PlannedState: &dv}, err
}

func (p *provider) ApplyResourceChange(_ context.Context, req *tfprotov6.ApplyResourceChangeRequest) (*tfprotov6.ApplyResourceChangeResponse, error) {
	serverType := typeOf(req.TypeName)
	planned, err := req.PlannedState.Unmarshal(serverType)
	if err != nil {
		return nil, err
	}
	if planned.IsNull() {
		return &tfprotov6.ApplyResourceChangeResponse{NewState: req.PlannedState}, nil
	}
	var m map[string]tftypes.Value
	if err := planned.As(&m); err != nil {
		return nil, err
	}
	var name string
	_ = m[nameAttr(req.TypeName)].As(&name)
	if err := slow(name); err != nil {
		return &tfprotov6.ApplyResourceChangeResponse{NewState: req.PriorState, Diagnostics: []*tfprotov6.Diagnostic{{Severity: tfprotov6.DiagnosticSeverityError, Summary: "The cloud refused the request", Detail: err.Error()}}}, nil
	}
	if !m["id"].IsKnown() || m["id"].IsNull() {
		m["id"] = tftypes.NewValue(tftypes.String, "srv-"+name)
	}
	if req.TypeName == "demo_account" {
		var password, version string
		if cfg, err := req.Config.Unmarshal(serverType); err == nil {
			var cm map[string]tftypes.Value
			if cfg.As(&cm) == nil {
				_ = cm["password"].As(&password)
				_ = cm["password_version"].As(&version)
			}
		}
		p.received("account %s version=%s password=%s", name, version, password)
		m["password"] = tftypes.NewValue(tftypes.String, nil)
	}
	var id string
	_ = m["id"].As(&id)
	p.mu.Lock()
	if objs := p.catalog(); !slices.ContainsFunc(objs, func(o object) bool { return o.ID == id }) {
		o := object{ID: id, Name: name, Region: "eu"}
		if req.TypeName == "demo_bucket" {
			o.Type = "demo_bucket"
		}
		p.setCatalog(append(objs, o))
	}
	p.mu.Unlock()
	dv, err := tfprotov6.NewDynamicValue(serverType, tftypes.NewValue(serverType, m))
	return &tfprotov6.ApplyResourceChangeResponse{NewState: &dv}, err
}

func (p *provider) ImportResourceState(_ context.Context, req *tfprotov6.ImportResourceStateRequest) (*tfprotov6.ImportResourceStateResponse, error) {
	fail := func(format string, args ...any) (*tfprotov6.ImportResourceStateResponse, error) {
		return &tfprotov6.ImportResourceStateResponse{Diagnostics: []*tfprotov6.Diagnostic{{
			Severity: tfprotov6.DiagnosticSeverityError, Summary: fmt.Sprintf(format, args...),
		}}}, nil
	}
	// What names the object: an id, or an identity. A bucket has no id.
	var want func(object) bool
	switch {
	case req.Identity != nil && req.Identity.IdentityData != nil:
		idType := identityType
		if req.TypeName == "demo_bucket" {
			idType = bucketIdentityType
		}
		v, err := req.Identity.IdentityData.Unmarshal(idType)
		if err != nil {
			return fail("the identity does not fit: %v", err)
		}
		var m map[string]tftypes.Value
		if err := v.As(&m); err != nil {
			return nil, err
		}
		get := func(name string) string {
			var s string
			_ = m[name].As(&s)
			return s
		}
		if req.TypeName == "demo_bucket" {
			want = func(o object) bool {
				return o.Type == "demo_bucket" && o.Name == get("bucket") && (get("region") == "" || get("region") == o.Region) && (get("account_id") == "" || get("account_id") == accountID)
			}
		} else {
			want = func(o object) bool {
				return o.Type == "" && o.ID == get("id") && (get("region") == "" || get("region") == o.Region)
			}
		}
	case req.TypeName == "demo_bucket":
		return fail("a demo_bucket has no id: import it by its identity (account_id, bucket and region)")
	default:
		want = func(o object) bool { return o.Type == "" && o.ID == req.ID }
	}
	p.mu.Lock()
	objs := p.catalog()
	p.mu.Unlock()
	for _, o := range objs {
		if !want(o) {
			continue
		}
		var st tftypes.Value
		if req.TypeName == "demo_bucket" {
			st = tftypes.NewValue(bucketType, map[string]tftypes.Value{
				"id": tftypes.NewValue(tftypes.String, o.ID), "bucket": tftypes.NewValue(tftypes.String, o.Name),
			})
		} else {
			st = tftypes.NewValue(serverType, map[string]tftypes.Value{
				"id": tftypes.NewValue(tftypes.String, o.ID), "name": tftypes.NewValue(tftypes.String, o.Name),
				"size": tftypes.NewValue(tftypes.String, "large"), "secret": tftypes.NewValue(tftypes.String, "hunter2"),
			})
		}
		dv, err := tfprotov6.NewDynamicValue(typeOf(req.TypeName), st)
		return &tfprotov6.ImportResourceStateResponse{ImportedResources: []*tfprotov6.ImportedResource{{TypeName: req.TypeName, State: &dv}}}, err
	}
	return fail("no such %s", req.TypeName)
}

func (p *provider) ValidateListResourceConfig(context.Context, *tfprotov6.ValidateListResourceConfigRequest) (*tfprotov6.ValidateListResourceConfigResponse, error) {
	return &tfprotov6.ValidateListResourceConfigResponse{}, nil
}

func (p *provider) ListResource(_ context.Context, req *tfprotov6.ListResourceRequest) (*tfprotov6.ListResourceServerStream, error) {
	p.mu.Lock()
	objs := p.catalog()
	p.mu.Unlock()
	if p.dir != "" {
		if b, err := os.ReadFile(filepath.Join(p.dir, "fail")); err == nil {
			return nil, fmt.Errorf("%s", strings.TrimSpace(string(b)))
		}
		if f, err := os.OpenFile(filepath.Join(p.dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			fmt.Fprintln(f, "list")
			f.Close()
		}
	}
	cfg, err := req.Config.Unmarshal(listType)
	if err != nil {
		return nil, err
	}
	var m map[string]tftypes.Value
	var region string
	if cfg.As(&m) == nil {
		_ = m["region"].As(&region)
	}
	return &tfprotov6.ListResourceServerStream{Results: func(yield func(tfprotov6.ListResourceResult) bool) {
		n := int64(0)
		for _, o := range objs {
			if o.typeName() != req.TypeName || (region != "" && o.Region != region) {
				continue
			}
			var id tftypes.Value
			idType := identityType
			if o.Type == "demo_bucket" {
				idType = bucketIdentityType
				id = tftypes.NewValue(idType, map[string]tftypes.Value{
					"account_id": tftypes.NewValue(tftypes.String, accountID), "bucket": tftypes.NewValue(tftypes.String, o.Name), "region": tftypes.NewValue(tftypes.String, o.Region),
				})
			} else {
				id = tftypes.NewValue(idType, map[string]tftypes.Value{
					"id": tftypes.NewValue(tftypes.String, o.ID), "region": tftypes.NewValue(tftypes.String, o.Region),
				})
			}
			dv, _ := tfprotov6.NewDynamicValue(idType, id)
			if !yield(tfprotov6.ListResourceResult{DisplayName: o.Name, Identity: &tfprotov6.ResourceIdentityData{IdentityData: &dv}}) {
				return
			}
			if n++; req.Limit > 0 && n >= req.Limit {
				return
			}
		}
	}}, nil
}

// slow makes an apply take time and, for a name that FAKEPROVIDER_FAIL lists, fail: for
// trying how a run looks while it works. FAKEPROVIDER_APPLY_MS is the time of the
// quickest apply in milliseconds; the others take up to ten times as long, by name, so
// that the same names are slow on every run.
func slow(name string) error {
	for _, f := range strings.Split(os.Getenv("FAKEPROVIDER_FAIL"), ",") {
		if f != "" && f == name {
			time.Sleep(time.Second)
			return fmt.Errorf("the quota for %s is used up", name)
		}
	}
	ms, _ := strconv.Atoi(os.Getenv("FAKEPROVIDER_APPLY_MS"))
	if ms <= 0 {
		return nil
	}
	h := 0
	for _, r := range name {
		h = h*31 + int(r)
	}
	if h < 0 {
		h = -h
	}
	time.Sleep(time.Duration(ms*(1+h%10)) * time.Millisecond)
	return nil
}
