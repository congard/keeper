package plugin

import "testing"

type configA struct{}
type configB struct{}
type configC struct{}

// Value receivers so both fakeLoader[C]{} and &fakeLoader[C]{} satisfy Loader
type fakeLoader[C any] struct {
	name string
}

func (l fakeLoader[C]) Name() string {
	return l.name
}

func (l fakeLoader[C]) ConfigSchema() any {
	return new(C)
}

func (l fakeLoader[C]) Load(any, Plugin) (Plugin, error) {
	return nil, nil
}

type wantEntry struct {
	loader   Loader
	children []wantEntry
}

// checkTree asserts the exact tree shape by loader identity, ignoring sibling order
func checkTree(t *testing.T, got Entries, want []wantEntry) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d", len(got), len(want))
	}
	for _, w := range want {
		var match *Entry
		for _, g := range got {
			if g.Loader() == w.loader {
				match = g
				break
			}
		}
		if match == nil {
			t.Fatalf("loader %q (%T) not found among siblings", w.loader.Name(), w.loader)
		}
		checkTree(t, match.Children(), w.children)
	}
}

func TestRegister_RejectsDuplicates(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		original  Loader
		duplicate Loader
	}{
		{"same type, new instance", &fakeLoader[configA]{name: "first"}, &fakeLoader[configA]{name: "second"}},
		{"same name, different type", &fakeLoader[configA]{name: "dup"}, &fakeLoader[configB]{name: "dup"}},
		{"value then pointer", fakeLoader[configA]{name: "value"}, &fakeLoader[configA]{name: "pointer"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := NewRegistry()
			if err := r.Register(tc.original); err != nil {
				t.Fatalf("register original: %v", err)
			}
			if err := r.Register(tc.duplicate); err == nil {
				t.Fatal("expected duplicate registration to fail")
			}
			entries, err := r.RegisteredLoaders()
			if err != nil {
				t.Fatalf("RegisteredLoaders: %v", err)
			}
			if len(entries) != 1 {
				t.Fatalf("got %d root entries, want 1 (duplicate must not be stored)", len(entries))
			}
			if entries[0].Loader() != tc.original {
				t.Fatalf("stored loader is %T, want the original %T", entries[0].Loader(), tc.original)
			}
		})
	}
}

func TestRegisterWithParent_RejectsSelfParent(t *testing.T) {
	t.Parallel()

	r := NewRegistry()
	if err := r.RegisterWithParent[*fakeLoader[configA]](&fakeLoader[configA]{name: "self"}); err == nil {
		t.Fatal("expected self-parent registration to fail")
	}
	entries, err := r.RegisteredLoaders()
	if err != nil {
		t.Fatalf("RegisteredLoaders: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("got %d entries, want none (rejected loader must not be stored)", len(entries))
	}
}

func TestRegisteredLoaders_Tree(t *testing.T) {
	t.Parallel()

	root := &fakeLoader[configA]{name: "root"}
	child := &fakeLoader[configB]{name: "child"}
	grandchild := &fakeLoader[configC]{name: "grandchild"}
	valueParent := fakeLoader[configA]{name: "parent"}
	child1 := &fakeLoader[configB]{name: "child1"}
	child2 := &fakeLoader[configC]{name: "child2"}
	orphan := &fakeLoader[configB]{name: "orphan"}

	cases := []struct {
		name     string
		register func(r *Registry) error
		want     []wantEntry
		wantErr  bool
	}{
		{
			name: "scrambled three-level chain",
			register: func(r *Registry) error {
				if err := r.RegisterWithParent[*fakeLoader[configB]](grandchild); err != nil {
					return err
				}
				if err := r.Register(root); err != nil {
					return err
				}
				return r.RegisterWithParent[*fakeLoader[configA]](child)
			},
			want: []wantEntry{{root, []wantEntry{{child, []wantEntry{{grandchild, nil}}}}}},
		},
		{
			name: "shared value parent, children first",
			register: func(r *Registry) error {
				if err := r.RegisterWithParent[*fakeLoader[configA]](child1); err != nil {
					return err
				}
				if err := r.RegisterWithParent[*fakeLoader[configA]](child2); err != nil {
					return err
				}
				return r.Register(valueParent)
			},
			want: []wantEntry{{valueParent, []wantEntry{{child1, nil}, {child2, nil}}}},
		},
		{
			name: "unregistered parent type",
			register: func(r *Registry) error {
				return r.RegisterWithParent[*fakeLoader[configA]](orphan)
			},
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := NewRegistry()
			if err := tc.register(r); err != nil {
				t.Fatalf("setup: %v", err)
			}
			entries, err := r.RegisteredLoaders()
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an error for the unregistered parent")
				}
				if entries != nil {
					t.Fatalf("expected nil entries on error, got %d", len(entries))
				}
				return
			}
			if err != nil {
				t.Fatalf("RegisteredLoaders: %v", err)
			}
			checkTree(t, entries, tc.want)

			again, err := r.RegisteredLoaders()
			if err != nil {
				t.Fatalf("second RegisteredLoaders: %v", err)
			}
			checkTree(t, again, tc.want)
		})
	}
}
