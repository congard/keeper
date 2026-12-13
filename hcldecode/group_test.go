package hcldecode

import (
	"context"
	"errors"
	"slices"
	"testing"

	"keeper/plugin"

	"github.com/hashicorp/hcl/v2"
)

type loadCall struct {
	loader string
	config any
	parent plugin.Plugin
	plugin *fakePlugin
}

type loadLog struct {
	calls []loadCall
}

func (l *loadLog) record(loader string, config any, parent plugin.Plugin, p *fakePlugin) {
	l.calls = append(l.calls, loadCall{
		loader: loader,
		config: config,
		parent: parent,
		plugin: p,
	})
}

func (l *loadLog) order() []string {
	names := make([]string, len(l.calls))
	for i, c := range l.calls {
		names[i] = c.loader
	}
	return names
}

type fakePlugin struct {
	runs   int
	closes int
}

func (p *fakePlugin) Run(context.Context) error {
	p.runs++
	return nil
}

func (p *fakePlugin) Close() error {
	p.closes++
	return nil
}

type fakeLoader[C any] struct {
	name string
	log  *loadLog
	err  error
}

func (l *fakeLoader[C]) Name() string {
	return l.name
}

func (l *fakeLoader[C]) ConfigSchema() any {
	return new(C)
}

func (l *fakeLoader[C]) Load(config any, parent plugin.Plugin) (plugin.Plugin, error) {
	if l.err != nil {
		return nil, l.err
	}
	p := &fakePlugin{}
	if l.log != nil {
		l.log.record(l.name, config, parent, p)
	}
	return p, nil
}

func newRegistry(t *testing.T, loaders ...plugin.Loader) *plugin.Registry {
	t.Helper()
	r := plugin.NewRegistry()
	for _, l := range loaders {
		if err := r.Register(l); err != nil {
			t.Fatalf("register %q: %v", l.Name(), err)
		}
	}
	return r
}

type parentConfig struct {
	Name string `hcl:"name,label"`
	Mode string `hcl:"mode,optional"`
}

type partialParentConfig struct {
	Name   string   `hcl:"name,label"`
	Mode   string   `hcl:"mode,optional"`
	Remain hcl.Body `hcl:",remain"`
}

type childConfig struct {
	Name  string `hcl:"name,label"`
	Value int    `hcl:"value"`
}

func TestBuildGroupFromSource_NestedTree(t *testing.T) {
	t.Parallel()
	log := &loadLog{}

	const treeSource = `parent "p1" {
  mode = "fast"
  child "c1" { value = 7 }
  child "c2" { value = 8 }
}
parent "p2" { mode = "slow" }
`

	r := newRegistry(t, &fakeLoader[partialParentConfig]{name: "parent", log: log})
	if err := r.RegisterWithParent[*fakeLoader[partialParentConfig]](&fakeLoader[childConfig]{name: "child", log: log}); err != nil {
		t.Fatalf("register child: %v", err)
	}

	group, diags := BuildGroupFromSource([]byte(treeSource), "tree.hcl", GroupConfig{PluginRegistry: r})
	if diags.HasErrors() {
		t.Fatalf("unexpected diags: %s", diags.Error())
	}
	if group == nil {
		t.Fatal("expected a group, got nil")
	}

	wantOrder := []string{"parent", "child", "child", "parent"}
	if got := log.order(); !slices.Equal(got, wantOrder) {
		t.Fatalf("execute order = %v, want %v", got, wantOrder)
	}

	p1 := log.calls[0]
	if p1.parent != nil {
		t.Errorf("root parent = %v, want nil", p1.parent)
	}
	if cfg := p1.config.(*partialParentConfig); cfg.Name != "p1" || cfg.Mode != "fast" {
		t.Errorf("parent config = %+v, want label p1 and mode fast", cfg)
	}

	for i, want := range []childConfig{{"c1", 7}, {"c2", 8}} {
		call := log.calls[i+1]
		if cfg := call.config.(*childConfig); *cfg != want {
			t.Errorf("child config = %+v, want %+v", cfg, want)
		}
		if call.parent != p1.plugin {
			t.Errorf("child %d parent = %v, want the p1 plugin instance", i, call.parent)
		}
	}

	if err := group.Run(context.Background()); err != nil {
		t.Fatalf("group run: %v", err)
	}
	for _, c := range log.calls {
		if c.plugin.runs != 1 {
			t.Errorf("plugin %q ran %d time(s), want 1", c.loader, c.plugin.runs)
		}
	}
	if err := group.Close(); err != nil {
		t.Fatalf("group close: %v", err)
	}
}

func TestBuildGroupFromSource_UnknownBlocks(t *testing.T) {
	t.Parallel()

	t.Run("warning when allowed", func(t *testing.T) {
		t.Parallel()
		log := &loadLog{}
		r := newRegistry(t, &fakeLoader[parentConfig]{name: "parent", log: log})

		group, diags := BuildGroupFromSource([]byte(`mystery {}
parent "p" {}`), "unknown.hcl", GroupConfig{
			PluginRegistry:      r,
			AllowUnknownPlugins: true,
		})
		if diags.HasErrors() {
			t.Fatalf("unexpected errors: %s", diags.Error())
		}
		if len(diags) != 1 || diags[0].Severity != hcl.DiagWarning {
			t.Fatalf("diags = %v, want one warning", diags)
		}
		if group == nil {
			t.Fatal("expected a group, got nil")
		}
		if got := log.order(); !slices.Equal(got, []string{"parent"}) {
			t.Errorf("executed %v, want only the known parent", got)
		}
		if err := group.Run(context.Background()); err != nil {
			t.Fatalf("group run with default runner: %v", err)
		}
		if err := group.Close(); err != nil {
			t.Fatalf("group close: %v", err)
		}
	})

	t.Run("silently skipped in partial parent", func(t *testing.T) {
		t.Parallel()
		log := &loadLog{}
		r := newRegistry(t, &fakeLoader[partialParentConfig]{name: "partial", log: log})

		group, diags := BuildGroupFromSource([]byte(`partial "p" {
  mystery {}
}
`), "partial.hcl", GroupConfig{
			PluginRegistry: r,
		})
		if len(diags) != 0 {
			t.Fatalf("diags = %v, want none for unknown blocks in a partial parent", diags)
		}
		if group == nil {
			t.Fatal("expected a group, got nil")
		}
		if got := log.order(); !slices.Equal(got, []string{"partial"}) {
			t.Errorf("executed %v, want only the partial parent", got)
		}
		if err := group.Close(); err != nil {
			t.Fatalf("group close: %v", err)
		}
	})
}

func TestBuildGroupFromSource_InvalidConfigNotExecuted(t *testing.T) {
	t.Parallel()
	log := &loadLog{}
	r := newRegistry(t, &fakeLoader[parentConfig]{name: "parent", log: log})

	group, diags := BuildGroupFromSource([]byte(`parent {}`), "invalid.hcl", GroupConfig{PluginRegistry: r})
	if group != nil {
		t.Error("expected nil group on error")
	}
	if !diags.HasErrors() {
		t.Fatalf("expected error diagnostics, got %v", diags)
	}
	if len(log.calls) != 0 {
		t.Errorf("executed %v, want nothing for an invalid config", log.order())
	}
}

func TestBuildGroupFromSource_ClosesPartialGroupOnError(t *testing.T) {
	t.Parallel()
	log := &loadLog{}
	r := newRegistry(t,
		&fakeLoader[parentConfig]{name: "ok", log: log},
		&fakeLoader[partialParentConfig]{name: "bad", err: errors.New("bad")},
	)

	source := `ok "a" {}
bad "b" {}
bad "c" {}
`
	group, diags := BuildGroupFromSource([]byte(source), "cleanup.hcl", GroupConfig{PluginRegistry: r})
	if group != nil {
		t.Error("expected nil group on error")
	}
	if len(diags) != 2 {
		t.Fatalf("got %d diagnostics, want 2 (one per failing block)", len(diags))
	}
	if len(log.calls) != 1 {
		t.Fatalf("loaded %d plugin(s), want only the ok one; failed loads must not be recorded", len(log.calls))
	}
	if p := log.calls[0].plugin; p.closes != 1 {
		t.Errorf("ok plugin closed %d time(s), want exactly 1", p.closes)
	}
}

func expectPanic(t *testing.T) {
	t.Helper()
	if recover() == nil {
		t.Fatal("expected a panic, got none")
	}
}

func TestBuildGroupFromSource_PanicsOnCallerMisuse(t *testing.T) {
	t.Parallel()

	t.Run("bad schema", func(t *testing.T) {
		t.Parallel()
		defer expectPanic(t)
		r := newRegistry(t, &fakeLoader[int]{name: "bad_schema"})
		_, _ = BuildGroupFromSource([]byte(`bad_schema {}`), "panic.hcl", GroupConfig{PluginRegistry: r})
	})

	t.Run("unregistered parent type", func(t *testing.T) {
		t.Parallel()
		defer expectPanic(t)
		r := plugin.NewRegistry()
		if err := r.RegisterWithParent[*fakeLoader[partialParentConfig]](&fakeLoader[childConfig]{name: "child"}); err != nil {
			t.Fatalf("register orphan child: %v", err)
		}
		_, _ = BuildGroupFromSource([]byte(`anything {}`), "panic.hcl", GroupConfig{PluginRegistry: r})
	})
}
