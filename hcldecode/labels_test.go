package hcldecode

import (
	"testing"

	"github.com/hashicorp/hcl/v2"
)

const (
	rangeWidth = 4
	rangeGap   = 1
)

// typeSlot holds the block type token; label slots follow it.
const typeSlot = 0

// rng returns the n-th dummy range slot on line 1. Ranges never overlap.
func rng(n int) hcl.Range {
	start := 1 + n*(rangeWidth+rangeGap)
	return hcl.Range{
		Filename: "c.hcl",
		Start:    hcl.Pos{Line: 1, Column: start},
		End:      hcl.Pos{Line: 1, Column: start + rangeWidth},
	}
}

func labelRng(n int) hcl.Range {
	return rng(typeSlot + 1 + n)
}

func blockOf(labels []string, labelRanges []hcl.Range) *hcl.Block {
	b := &hcl.Block{
		Type:        "test",
		Labels:      labels,
		LabelRanges: labelRanges,
		TypeRange:   rng(typeSlot),
	}

	last := b.TypeRange
	if len(labelRanges) > 0 {
		last = labelRanges[len(labelRanges)-1]
	}
	b.DefRange = hcl.RangeBetween(b.TypeRange, last)

	return b
}

type orderCanonical struct {
	Foo      string    `hcl:"foo,label"`
	Bar      string    `hcl:"bar,label"`
	FooRange hcl.Range `hcl:"foo,label_range"`
	BarRange hcl.Range `hcl:"bar,label_range"`
}

type orderRangeFirst struct {
	BarRange hcl.Range `hcl:"bar,label_range"`
	Foo      string    `hcl:"foo,label"`
	Bar      string    `hcl:"bar,label"`
}

type orderInterleaved struct {
	Foo      string    `hcl:"foo,label"`
	FooRange hcl.Range `hcl:"foo,label_range"`
	Bar      string    `hcl:"bar,label"`
	BarRange hcl.Range `hcl:"bar,label_range"`
}

// TestDecodeLabels_FieldOrder checks that field order does not matter: only
// "label" fields claim positions, and "label_range" fields match by name.
func TestDecodeLabels_FieldOrder(t *testing.T) {
	labels := []string{"AAA", "BBB"}
	ranges := []hcl.Range{labelRng(0), labelRng(1)}

	cases := []struct {
		name  string
		desc  string
		cfg   any
		check func(t *testing.T, cfg any)
	}{
		{
			name: "labels then ranges",
			desc: "baseline layout, all labels followed by all ranges",
			cfg:  &orderCanonical{},
			check: func(t *testing.T, cfg any) {
				c := cfg.(*orderCanonical)
				assertLabel(t, "Foo", c.Foo, "AAA")
				assertLabel(t, "Bar", c.Bar, "BBB")
				assertRange(t, "FooRange", c.FooRange, ranges[0])
				assertRange(t, "BarRange", c.BarRange, ranges[1])
			},
		},
		{
			name: "range before labels",
			desc: "a range declared before the labels must not claim a header position",
			cfg:  &orderRangeFirst{},
			check: func(t *testing.T, cfg any) {
				c := cfg.(*orderRangeFirst)
				assertLabel(t, "Foo", c.Foo, "AAA")
				assertLabel(t, "Bar", c.Bar, "BBB")
				assertRange(t, "BarRange", c.BarRange, ranges[1])
			},
		},
		{
			name: "interleaved",
			desc: "labels and ranges alternating",
			cfg:  &orderInterleaved{},
			check: func(t *testing.T, cfg any) {
				c := cfg.(*orderInterleaved)
				assertLabel(t, "Foo", c.Foo, "AAA")
				assertLabel(t, "Bar", c.Bar, "BBB")
				assertRange(t, "FooRange", c.FooRange, ranges[0])
				assertRange(t, "BarRange", c.BarRange, ranges[1])
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Log(tc.desc)

			diags := DecodeLabels(tc.cfg, blockOf(labels, ranges))
			if diags.HasErrors() {
				t.Fatalf("unexpected diags: %s", diags.Error())
			}
			tc.check(t, tc.cfg)
		})
	}
}

func assertLabel(t *testing.T, field, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %q, want %q", field, got, want)
	}
}

func assertRange(t *testing.T, field string, got, want hcl.Range) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %v, want %v", field, got, want)
	}
}

type validCfg struct {
	Name string `hcl:"name,label"`
}

type nonStringLabel struct {
	Name int `hcl:"name,label"`
}

type duplicateLabel struct {
	A string `hcl:"name,label"`
	B string `hcl:"name,label"`
}

type orphanRange struct {
	Name hcl.Range `hcl:"name,label_range"`
}

// TestDecodeLabels_Panics covers caller and struct-tag misuse. These are
// Go-side mistakes, so they panic rather than producing diagnostics.
func TestDecodeLabels_Panics(t *testing.T) {
	one := blockOf([]string{"x"}, []hcl.Range{labelRng(0)})

	cases := []struct {
		name  string
		cfg   any
		block *hcl.Block
	}{
		{
			name:  "nil block",
			cfg:   &validCfg{},
			block: nil,
		},
		{
			name:  "not a pointer",
			cfg:   validCfg{},
			block: one,
		},
		{
			name:  "label/range count mismatch",
			cfg:   &validCfg{},
			block: blockOf([]string{"x"}, nil),
		},
		{
			name:  "label field is not a string",
			cfg:   &nonStringLabel{},
			block: one,
		},
		{
			name:  "duplicate label tag",
			cfg:   &duplicateLabel{},
			block: one,
		},
		{
			name:  "label_range without label",
			cfg:   &orphanRange{},
			block: one,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("expected a panic, got none")
				}
			}()
			_ = DecodeLabels(tc.cfg, tc.block)
		})
	}
}

func TestDecodeLabels_NoMutationOnPanic(t *testing.T) {
	type mixed struct {
		Orphan hcl.Range `hcl:"name,label_range"` // no matching label field
		Other  string    `hcl:"other,label"`
	}

	cfg := &mixed{}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected a panic, got none")
			}
		}()
		_ = DecodeLabels(cfg, blockOf([]string{"value"}, []hcl.Range{labelRng(0)}))
	}()

	if cfg.Other != "" {
		t.Errorf("Other = %q, want it to stay empty on panic", cfg.Other)
	}
}

// TestDecodeLabels_LabelCount covers the HCL-side label count diagnostics:
// problems in the config yield diags and no panic.
func TestDecodeLabels_LabelCount(t *testing.T) {
	type twoLabels struct {
		Foo string `hcl:"foo,label"`
		Bar string `hcl:"bar,label"`
	}

	t.Run("extraneous label", func(t *testing.T) {
		block := blockOf([]string{"a", "b", "c"}, []hcl.Range{labelRng(0), labelRng(1), labelRng(2)})
		diags := DecodeLabels(&twoLabels{}, block)
		if len(diags) != 1 {
			t.Fatalf("got %d diagnostics, want 1", len(diags))
		}
		// The diagnostic should point at the extra label, not the block header.
		want := block.LabelRanges[2]
		if diags[0].Subject == nil || *diags[0].Subject != want {
			t.Errorf("Subject = %v, want the extra label %v", diags[0].Subject, want)
		}
	})

	t.Run("missing label", func(t *testing.T) {
		block := blockOf([]string{"a"}, []hcl.Range{labelRng(0)})
		diags := DecodeLabels(&twoLabels{}, block)
		if len(diags) != 1 {
			t.Fatalf("got %d diagnostics, want 1", len(diags))
		}
		// The header itself is the subject, since there is no label token to point at.
		if diags[0].Subject == nil || *diags[0].Subject != block.DefRange {
			t.Errorf("Subject = %v, want the block header %v", diags[0].Subject, block.DefRange)
		}
	})
}
