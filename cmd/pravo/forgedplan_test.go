package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pravo-systems/pravo/internal/engine"
	"github.com/pravo-systems/pravo/internal/state"
)

// forgedEstate is a sealed state with roles: ada is a writer and dan a reader. It holds the
// servers one, two and prod, of the ids srv-one, srv-two and srv-prod.
type forgedEstate struct {
	*s3Env
	rt   *runContext
	prov *demoProvider
	dan  *state.Store
}

func newForgedEstate(t *testing.T) *forgedEstate {
	t.Helper()
	rt := &runContext{}
	requireSealing(t)
	prov := newDemoProvider(t)
	ids := isolateIdentities(t, rt)
	f := &forgedEstate{s3Env: newS3Env(t, false), rt: rt, prov: prov}
	_, adaLine := person(t, ids, "ada")
	dan, danLine := person(t, ids, "dan")
	f.readers(t, adaLine+" role:writer", danLine+" role:reader")
	settings, err := os.ReadFile(filepath.Join(f.dir, "main.cue"))
	if err != nil {
		t.Fatal(err)
	}
	head := strings.Replace(string(settings), "package t\n", "package t\n\nimport demo \"pravo.dev/providers/demo/demo\"\n", 1)
	mustWrite(t, f.dir, "main.cue", head+"\n$demo: demo.#Provider & {$path: "+string(mustJSON(t, demoBinary))+"}\n")
	f.declare(t, server("one", "")+server("two", "")+server("prod", ""))
	for _, args := range [][]string{{"init"}, {"protect", "init", "--encrypt", "--yes"}, {"--identity", "ada", "apply", "--auto-approve"}} {
		if text, code := runPravo(t, rt, f.dir, args...); code != 0 {
			t.Fatalf("%v exited %d:\n%s", args, code, text)
		}
	}
	if f.dan, err = state.OpenBackendWith(context.Background(), f.backend(t), state.Options{Identity: dan}); err != nil {
		t.Fatal(err)
	}
	return f
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func server(name, size string) string {
	if size != "" {
		size = ", size: \"" + size + "\""
	}
	return name + ": $demo.#Resource.demo_server & {name: \"" + name + "\"" + size + "}\n"
}

func (f *forgedEstate) declare(t *testing.T, body string) {
	t.Helper()
	mustWrite(t, f.dir, "servers.cue", "package t\n\n"+body)
}

// planOfDan stores the plan of the specification as dan, who may only read the state.
func (f *forgedEstate) planOfDan(t *testing.T) string {
	t.Helper()
	text, code := runPravo(t, f.rt, f.dir, "--identity", "dan", "plan", "--store")
	id := storedID.FindString(text)
	if code != 0 && code != 2 || id == "" {
		t.Fatalf("a reader's plan --store exited %d:\n%s", code, text)
	}
	return id
}

// forge stores the plan id again as dan would after changing it by hand.
func (f *forgedEstate) forge(t *testing.T, id string, edit func(changes map[string]map[string]any)) string {
	t.Helper()
	ctx := context.Background()
	ps := engine.NewPlanStoreFor(f.dan)
	pf, _, err := ps.ReadFile(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(mustJSON(t, pf), &doc); err != nil {
		t.Fatal(err)
	}
	byAddr := map[string]map[string]any{}
	for _, c := range doc["changes"].([]any) {
		m := c.(map[string]any)
		byAddr[m["addr"].(string)] = m
	}
	edit(byAddr)
	meta, err := ps.Meta(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := ps.Put(ctx, mustJSON(t, doc), meta); err != nil {
		t.Fatal(err)
	}
	return meta.ID
}

// swap replaces a text in a value of a change by one of the same length.
func swap(t *testing.T, change map[string]any, field, from, to string) {
	t.Helper()
	text, _ := change[field].(string)
	b, err := base64.StdEncoding.DecodeString(text)
	if err != nil || len(from) != len(to) || !bytes.Contains(b, []byte(from)) {
		t.Fatalf("%s holds no %q: %v", field, from, err)
	}
	change[field] = base64.StdEncoding.EncodeToString(bytes.ReplaceAll(b, []byte(from), []byte(to)))
}

// A reader can store a plan and may not change the state. A plan that a reader changed by
// hand makes the apply of a writer touch nothing that a plan of the writer would not.
func TestAWriterDoesNotApplyWhatAReaderForged(t *testing.T) {
	refused := func(t *testing.T, f *forgedEstate, id, want string) {
		t.Helper()
		before := string(mustJSON(t, f.prov.catalog()))
		text, code := runPravo(t, f.rt, f.dir, "--identity", "ada", "apply", id)
		if code != 3 || !strings.Contains(text, want) {
			t.Errorf("a writer's apply of the forged %s exited %d, want 3 and %q:\n%s", id, code, want, text)
		}
		if now := string(mustJSON(t, f.prov.catalog())); now != before {
			t.Errorf("the apply changed the servers:\n%s\n%s", before, now)
		}
	}
	t.Run("the object behind a removed resource", func(t *testing.T) {
		f := newForgedEstate(t)
		f.declare(t, server("two", "")+server("prod", ""))
		id := f.forge(t, f.planOfDan(t), func(c map[string]map[string]any) { swap(t, c["one"], "prior", "srv-one", "srv-two") })
		refused(t, f, id, `one: the saved plan shows the object "srv-two", the state records "srv-one"`)
	})
	t.Run("the object behind an update", func(t *testing.T) {
		f := newForgedEstate(t)
		f.declare(t, server("one", "big")+server("two", "")+server("prod", ""))
		id := f.forge(t, f.planOfDan(t), func(c map[string]map[string]any) {
			swap(t, c["one"], "prior", "srv-one", "srv-two")
			swap(t, c["one"], "planned", "srv-one", "srv-two")
		})
		refused(t, f, id, `one: the saved plan shows the object "srv-two", the state records "srv-one"`)
	})
	t.Run("a removal that the specification does not make", func(t *testing.T) {
		f := newForgedEstate(t)
		f.declare(t, server("one", "")+server("prod", ""))
		id := f.forge(t, f.planOfDan(t), func(c map[string]map[string]any) {
			c["two"]["addr"], c["two"]["name"] = "prod", "prod"
			swap(t, c["two"], "prior", "srv-two", "srv-one")
		})
		refused(t, f, id, "prod")
	})
	t.Run("a value that the plan hides", func(t *testing.T) {
		f := newForgedEstate(t)
		f.declare(t, server("one", "big")+server("two", "")+server("prod", ""))
		id := f.forge(t, f.planOfDan(t), func(c map[string]map[string]any) { swap(t, c["one"], "planned", "\xa3big", "\xd4\x00\x00\xc0") })
		refused(t, f, id, "one: a plan made now differs in size")
	})
}

// A plan file carries the signature of the key that made it: that of a writer is applied as
// it is, and that of a reader, or one whose signature was taken off, is planned again.
func TestAPlanFileIsTakenAtTheWordOfAWriter(t *testing.T) {
	f := newForgedEstate(t)
	f.declare(t, server("one", "big")+server("two", "")+server("prod", ""))
	ctx := context.Background()
	files := map[string]string{}
	for _, who := range []string{"ada", "dan"} {
		files[who] = filepath.Join(f.dir, who+".plan")
		if text, code := runPravo(t, f.rt, f.dir, "--identity", who, "plan", "--out", files[who]); code != 0 && code != 2 {
			t.Fatalf("plan --out of %s exited %d:\n%s", who, code, text)
		}
	}
	data, err := os.ReadFile(files["ada"])
	if err != nil {
		t.Fatal(err)
	}
	at := bytes.Index(data, []byte(`"signature":`))
	if at < 0 {
		t.Fatalf("the plan file of ada has no signature: %.200s", data)
	}
	files["nobody"] = filepath.Join(f.dir, "nobody.plan")
	mustWrite(t, f.dir, "nobody.plan", strings.TrimRight(string(data[:at]), ", \n")+"}")

	t.Chdir(f.dir)
	f.rt.flags.Identity = "ada"
	defer func() { f.rt.flags.Identity = "" }()
	s, err := newSession(ctx, f.rt, sessionOptions{schemas: true, loadState: true, write: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	for who, trusted := range map[string]bool{"ada": true, "dan": false, "nobody": false} {
		pf, err := engine.ReadPlanFileWith(files[who], s.state.Sealer())
		if err != nil {
			t.Fatalf("%s: %v", who, err)
		}
		own, err := s.engine(f.rt, engine.Options{}).OwnPlan(ctx, pf)
		if err != nil {
			t.Fatalf("%s: %v", who, err)
		}
		if (own == pf) != trusted {
			t.Errorf("the plan file of %s is taken at its word: %v, want %v", who, own == pf, trusted)
		}
	}
	if text, code := runPravo(t, f.rt, f.dir, "--identity", "ada", "apply", files["dan"]); code != 0 || !strings.Contains(text, "1 changed") {
		t.Errorf("a writer's apply of an honest plan file of a reader exited %d:\n%s", code, text)
	}
}
