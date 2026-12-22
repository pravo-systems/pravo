// Package schema holds the provider-independent model of an OpenTofu provider
// schema, as returned by GetProviderSchema over protocol 5 or 6, plus the
// derivations pravo needs from it: implied tftypes types and CUE definitions.
package schema

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// NestingMode is how a nested block or nested attribute is arranged.
type NestingMode string

const (
	NestingInvalid NestingMode = ""
	NestingSingle  NestingMode = "single"
	NestingList    NestingMode = "list"
	NestingSet     NestingMode = "set"
	NestingMap     NestingMode = "map"
	NestingGroup   NestingMode = "group"
)

// Attribute is a single attribute of a block or nested object.
type Attribute struct {
	Name        string          `json:"name"`
	TypeJSON    json.RawMessage `json:"type,omitempty"`
	NestedType  *Object         `json:"nested_type,omitempty"`
	Description string          `json:"description,omitempty"`
	Required    bool            `json:"required,omitempty"`
	Optional    bool            `json:"optional,omitempty"`
	Computed    bool            `json:"computed,omitempty"`
	Sensitive   bool            `json:"sensitive,omitempty"`
	Deprecated  bool            `json:"deprecated,omitempty"`
	WriteOnly   bool            `json:"write_only,omitempty"`

	typ lazyType
}

// Object is a nested attribute type (protocol 6 only).
type Object struct {
	Attributes []*Attribute `json:"attributes"`
	Nesting    NestingMode  `json:"nesting"`
}

// Block is a configuration block: attributes plus nested block types.
type Block struct {
	Attributes  []*Attribute   `json:"attributes,omitempty"`
	BlockTypes  []*NestedBlock `json:"block_types,omitempty"`
	Description string         `json:"description,omitempty"`
	Deprecated  bool           `json:"deprecated,omitempty"`
}

// NestedBlock is a block type nested inside another block.
type NestedBlock struct {
	TypeName string      `json:"type_name"`
	Block    *Block      `json:"block"`
	Nesting  NestingMode `json:"nesting"`
	MinItems int64       `json:"min_items,omitempty"`
	MaxItems int64       `json:"max_items,omitempty"`
}

// Schema is a versioned block schema for a provider, resource or data source.
type Schema struct {
	Version int64  `json:"version"`
	Block   *Block `json:"block"`
}

// CacheVersion changes whenever the cached JSON form gains fields that
// older caches lack; stale caches are refetched from the provider.
const CacheVersion = 4

// What ProviderSchema.Call holds. A provider that serves without having been asked
// for its schema first announces the server capability get_provider_schema_optional.
// One that does not may learn its types only from that call.
const (
	CallOptional = "optional"
	CallNeeded   = "needed"
)

// CallOf is what ProviderSchema.Call holds for a provider that announces optional.
func CallOf(optional bool) string {
	if optional {
		return CallOptional
	}
	return CallNeeded
}

// ProviderSchema is everything pravo needs to know about a provider.
type ProviderSchema struct {
	CacheVersion int                  `json:"cache_version,omitempty"`
	Provider     *Schema              `json:"provider"`
	ProviderMeta *Schema              `json:"provider_meta,omitempty"`
	Resources    map[string]*Schema   `json:"resources"`
	DataSources  map[string]*Schema   `json:"data_sources"`
	Ephemerals   map[string]*Schema   `json:"ephemerals"`
	Functions    map[string]*Function `json:"functions"`
	// ListResources are the list resource types of the provider: what a
	// discovery asks to list. The schema of one is the scope that a discovery of
	// it can set.
	ListResources map[string]*Schema `json:"list_resources,omitempty"`

	// Call says whether the provider has to be asked for its schema each time it
	// starts: CallOptional or CallNeeded. It is empty in a cache that an earlier
	// pravo wrote.
	Call string `json:"call,omitempty"`

	// lazy is the pack that the types are read from when the schema was opened
	// with OpenPack; the maps then hold the types that were asked for. Read the
	// types of such a schema through Resource, DataSource, Ephemeral and Function.
	lazy *lazyPack
}

// Parameter is one parameter of a provider-defined function.
type Parameter struct {
	Name         string          `json:"name"`
	TypeJSON     json.RawMessage `json:"type"`
	AllowNull    bool            `json:"allow_null,omitempty"`
	AllowUnknown bool            `json:"allow_unknown,omitempty"`
	Description  string          `json:"description,omitempty"`

	typ lazyType
}

// lazyType is a type that is worked out when it is first asked for. The tasks
// of a plan ask for the types of one schema at the same time, so it is kept
// behind an atomic pointer: two that ask first both work it out, and come to
// the same type.
type lazyType struct{ p atomic.Pointer[tftypes.Type] }

func (l *lazyType) get(work func() tftypes.Type) tftypes.Type {
	if t := l.p.Load(); t != nil {
		return *t
	}
	t := work()
	l.p.Store(&t)
	return t
}

// Type returns the parameter's tftypes type.
func (p *Parameter) Type() tftypes.Type {
	return p.typ.get(func() tftypes.Type { return parseType(p.TypeJSON) })
}

// Function is a provider-defined function.
type Function struct {
	Parameters  []*Parameter    `json:"parameters"`
	Variadic    *Parameter      `json:"variadic,omitempty"`
	ReturnJSON  json.RawMessage `json:"return"`
	Summary     string          `json:"summary,omitempty"`
	Description string          `json:"description,omitempty"`
	Deprecated  bool            `json:"deprecated,omitempty"`

	ret lazyType
}

// ReturnType returns the function's declared result type.
func (f *Function) ReturnType() tftypes.Type {
	return f.ret.get(func() tftypes.Type { return parseType(f.ReturnJSON) })
}

func parseType(raw json.RawMessage) tftypes.Type {
	if len(raw) == 0 {
		return tftypes.DynamicPseudoType
	}
	t, err := tftypes.ParseJSONType(raw)
	if err != nil {
		return tftypes.DynamicPseudoType
	}
	return t
}

// SortedFunctionNames returns function names in order.
func (p *ProviderSchema) SortedFunctionNames() []string { return p.names(kindFunction) }

// Type returns the tftypes type of the attribute.
func (a *Attribute) Type() tftypes.Type {
	return a.typ.get(func() tftypes.Type {
		if a.NestedType != nil {
			return a.NestedType.Type()
		}
		// Unparseable types are treated as dynamic; the provider would reject
		// anything we send anyway.
		return parseType(a.TypeJSON)
	})
}

// Type returns the tftypes type implied by a nested attribute object.
func (o *Object) Type() tftypes.Type {
	obj := attributesType(o.Attributes)
	return nest(o.Nesting, obj)
}

// ObjectType returns the element object type of the nested attribute, without
// the collection wrapper.
func (o *Object) ObjectType() tftypes.Object {
	return attributesType(o.Attributes)
}

func attributesType(attrs []*Attribute) tftypes.Object {
	m := make(map[string]tftypes.Type, len(attrs))
	for _, a := range attrs {
		m[a.Name] = a.Type()
	}
	return tftypes.Object{AttributeTypes: m}
}

func nest(mode NestingMode, obj tftypes.Object) tftypes.Type {
	switch mode {
	case NestingList:
		return tftypes.List{ElementType: obj}
	case NestingSet:
		return tftypes.Set{ElementType: obj}
	case NestingMap:
		return tftypes.Map{ElementType: obj}
	default:
		return obj
	}
}

// Type returns the object type implied by the block, including nested blocks.
func (b *Block) Type() tftypes.Object {
	m := map[string]tftypes.Type{}
	for _, a := range b.Attributes {
		m[a.Name] = a.Type()
	}
	for _, nb := range b.BlockTypes {
		m[nb.TypeName] = nest(nb.Nesting, nb.Block.Type())
	}
	return tftypes.Object{AttributeTypes: m}
}

// Attribute looks up an attribute by name.
func (b *Block) Attribute(name string) *Attribute {
	for _, a := range b.Attributes {
		if a.Name == name {
			return a
		}
	}
	return nil
}

// BlockType looks up a nested block type by name.
func (b *Block) BlockType(name string) *NestedBlock {
	for _, nb := range b.BlockTypes {
		if nb.TypeName == name {
			return nb
		}
	}
	return nil
}

// Attribute looks up a nested attribute by name.
func (o *Object) Attribute(name string) *Attribute {
	for _, a := range o.Attributes {
		if a.Name == name {
			return a
		}
	}
	return nil
}

// SortedResourceNames returns resource type names in order.
func (p *ProviderSchema) SortedResourceNames() []string {
	return p.names(kindResource)
}

// SortedDataSourceNames returns data source type names in order.
func (p *ProviderSchema) SortedDataSourceNames() []string {
	return p.names(kindData)
}

// SortedEphemeralNames returns ephemeral resource type names in order.
func (p *ProviderSchema) SortedEphemeralNames() []string {
	return p.names(kindEphemeral)
}

// SortedListNames returns list resource type names in order.
func (p *ProviderSchema) SortedListNames() []string {
	return p.names(kindList)
}

// Sort orders attributes and block types by name, recursively, so that
// generated output is stable.
func (b *Block) Sort() {
	sort.Slice(b.Attributes, func(i, j int) bool { return b.Attributes[i].Name < b.Attributes[j].Name })
	sort.Slice(b.BlockTypes, func(i, j int) bool { return b.BlockTypes[i].TypeName < b.BlockTypes[j].TypeName })
	for _, a := range b.Attributes {
		if a.NestedType != nil {
			a.NestedType.sort()
		}
	}
	for _, nb := range b.BlockTypes {
		nb.Block.Sort()
	}
}

func (o *Object) sort() {
	sort.Slice(o.Attributes, func(i, j int) bool { return o.Attributes[i].Name < o.Attributes[j].Name })
	for _, a := range o.Attributes {
		if a.NestedType != nil {
			a.NestedType.sort()
		}
	}
}

// Sort orders everything in the provider schema for stable output.
func (p *ProviderSchema) Sort() {
	_ = p.Materialize()
	p.markDerivedSecrets()
	if p.Provider != nil && p.Provider.Block != nil {
		p.Provider.Block.Sort()
	}
	for _, s := range p.Resources {
		s.Block.Sort()
	}
	for _, s := range p.DataSources {
		s.Block.Sort()
	}
	for _, s := range p.Ephemerals {
		s.Block.Sort()
	}
	for _, s := range p.ListResources {
		s.Block.Sort()
	}
}

// Marshal encodes the schema for the on-disk cache.
func (p *ProviderSchema) Marshal() ([]byte, error) {
	if err := p.Materialize(); err != nil {
		return nil, err
	}
	p.CacheVersion = CacheVersion
	return json.MarshalIndent(p, "", " ")
}

// ErrStaleCache is returned by Unmarshal for caches written by an older
// pravo that lack fields this build needs.
var ErrStaleCache = errors.New("cached provider schema is from an older pravo")

// Unmarshal decodes a cached schema.
func Unmarshal(data []byte) (*ProviderSchema, error) {
	var p ProviderSchema
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("decoding cached provider schema: %w", err)
	}
	if p.CacheVersion < CacheVersion {
		return nil, ErrStaleCache
	}
	p.markDerivedSecrets()
	if p.Ephemerals == nil {
		p.Ephemerals = map[string]*Schema{}
	}
	if p.Functions == nil {
		p.Functions = map[string]*Function{}
	}
	if p.ListResources == nil {
		p.ListResources = map[string]*Schema{}
	}
	if p.Resources == nil {
		p.Resources = map[string]*Schema{}
	}
	if p.DataSources == nil {
		p.DataSources = map[string]*Schema{}
	}
	return &p, nil
}

// NameGuard matches the name of an attribute or a map key that says its value
// is a secret. A value so named is withheld whatever the schema says.
var NameGuard = regexp.MustCompile(`(?i)(password|passwd|secret|token|private_key|credential|api_key|access_key)`)

// derivedSecret matches the attributes that a provider computes from the content of a file
// or a value: its hashes and its encodings, and the id of a file whose id is the sha1 of its content.
var derivedSecret = regexp.MustCompile(`(^|_)(md5|sha1|sha256|sha512|base64|base64sha256|base64sha512|hash)($|_)|^content_|^id$`)

// markDerivedSecrets marks as sensitive the attributes that a provider computes from the
// secret content of a resource whose type says it is sensitive, such as the md5 and sha256
// of local_sensitive_file. A short secret can be recovered from an unsalted hash, so the
// hash is withheld wherever the content is. The provider does not mark them, since a
// hash is not a secret to it.
func (p *ProviderSchema) markDerivedSecrets() {
	for _, set := range []map[string]*Schema{p.Resources, p.DataSources} {
		for name, s := range set {
			markDerived(name, s)
		}
	}
}

// markDerived marks the computed hashes of one type, if its name says it is sensitive.
func markDerived(name string, s *Schema) {
	if !strings.Contains(name, "sensitive") || s == nil || s.Block == nil {
		return
	}
	for _, a := range s.Block.Attributes {
		if !a.Sensitive && derivedSecret.MatchString(a.Name) {
			a.Sensitive = true
		}
	}
}
