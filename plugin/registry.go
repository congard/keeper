package plugin

import (
	"fmt"
	"reflect"
)

type Entry struct {
	loader   Loader
	children Entries
}

type Entries []*Entry

type registryEntry struct {
	loader     Loader
	parentType reflect.Type // plain type, with pointer removed
}

type Registry struct {
	entries []registryEntry
}

var GlobalRegistry = NewRegistry()

func NewRegistry() *Registry {
	return &Registry{}
}

func removePointer(ty reflect.Type) reflect.Type {
	if ty == nil {
		return nil
	}
	if ty.Kind() == reflect.Pointer {
		return ty.Elem()
	}
	return ty
}

func (r *Registry) register(p registryEntry) error { // TODO: cycle detection?
	loaderType := removePointer(reflect.TypeOf(p.loader))
	for i := range r.entries {
		loader := r.entries[i].loader
		if removePointer(reflect.TypeOf(loader)) == loaderType {
			return fmt.Errorf(
				"plugin loader %q (%s) is already registered",
				p.loader.Name(), loaderType,
			)
		} else if loader.Name() == p.loader.Name() {
			return fmt.Errorf(
				"plugin loader with the same name %q (%s) is already registered",
				p.loader.Name(), loaderType,
			)
		}
	}
	r.entries = append(r.entries, p)
	return nil
}

func (r *Registry) Register(p Loader) error {
	return r.register(registryEntry{p, nil})
}

func (r *Registry) RegisterWithParent[L Loader](p Loader) error {
	parentType := removePointer(reflect.TypeFor[L]())
	if parentType == removePointer(reflect.TypeOf(p)) {
		return fmt.Errorf("plugin loader %q cannot be registered as its own parent", p.Name())
	}
	return r.register(registryEntry{p, parentType})
}

func (r *Registry) RegisteredLoaders() (Entries, error) {
	entries := make(map[*Loader]*Entry)
	root := Entry{nil, make(Entries, 0)}

	var visit func(*registryEntry) (*Entry, error)
	visit = func(details *registryEntry) (*Entry, error) {
		if entry, exists := entries[&details.loader]; exists {
			return entry, nil
		}

		entry := &Entry{details.loader, make(Entries, 0)}
		entries[&details.loader] = entry

		var parent *Entry
		if details.parentType == nil {
			parent = &root
		} else {
			for i := range r.entries {
				if removePointer(reflect.TypeOf(r.entries[i].loader)) == details.parentType {
					p, err := visit(&r.entries[i])
					if err != nil {
						return nil, err
					}
					parent = p
					break
				}
			}

			if parent == nil {
				return nil, fmt.Errorf(
					"plugin loader %q declares parent %s, but no plugin of that type is registered",
					details.loader.Name(), details.parentType,
				)
			}
		}

		parent.children = append(parent.children, entry)

		return entry, nil
	}

	for i := range r.entries {
		_, err := visit(&r.entries[i])
		if err != nil {
			return nil, err
		}
	}

	return root.children, nil
}

func (e *Entry) Loader() Loader {
	return e.loader
}

func (e *Entry) Children() Entries {
	return e.children
}
