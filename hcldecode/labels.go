package hcldecode

import (
	"fmt"
	"reflect"

	"github.com/hashicorp/hcl/v2"
)

// DecodeLabels fills cfg's "label" and "label_range" fields from a block
// header. Diagnostics report bad HCL; caller misuse panics, since it is a
// programming error rather than something a config author can fix.
func DecodeLabels(cfg any, block *hcl.Block) hcl.Diagnostics {
	if block == nil {
		panic("hcldecode: block must not be nil")
	}

	v := reflect.ValueOf(cfg)
	if v.Kind() != reflect.Pointer || v.Elem().Kind() != reflect.Struct {
		panic(fmt.Sprintf("hcldecode: target must be a pointer to struct, not %T", cfg))
	}

	v = v.Elem()
	ty := v.Type()

	labels, labelRanges := block.Labels, block.LabelRanges

	if len(labels) != len(labelRanges) {
		panic(fmt.Sprintf("hcldecode: got %d label(s) but %d label range(s); they must match", len(labels), len(labelRanges)))
	}

	const noIndex = -1

	type labelBinding struct {
		labelIndex int
		valueIndex int
		rangeIndex int
	}

	bindings := map[string]*labelBinding{}
	labelCount := 0

	bindingFor := func(name string) *labelBinding {
		if binding, exists := bindings[name]; exists {
			return binding
		}
		binding := &labelBinding{
			labelIndex: noIndex,
			valueIndex: noIndex,
			rangeIndex: noIndex,
		}
		bindings[name] = binding
		return binding
	}

	var diags hcl.Diagnostics

	for i := 0; i < ty.NumField(); i++ {
		f := ty.Field(i)
		name, kind := splitTag(f.Tag.Get("hcl"))
		switch kind {
		case tagKindLabel:
			if f.Type.Kind() != reflect.String {
				panic(fmt.Sprintf("hcldecode: field %s must be a string for a %q tag, not %s", f.Name, kind, f.Type))
			}
			binding := bindingFor(name)
			if binding.labelIndex == noIndex {
				binding.labelIndex = labelCount
				labelCount++
			} else if binding.valueIndex != noIndex {
				panic(fmt.Sprintf("hcldecode: more than one field is tagged %q,%s", name, tagKindLabel))
			}
			binding.valueIndex = i
		case tagKindLabelRange:
			if f.Type != reflect.TypeFor[hcl.Range]() {
				panic(fmt.Sprintf("hcldecode: field %s must be hcl.Range for a %q tag, not %s", f.Name, kind, f.Type))
			}
			binding := bindingFor(name)
			if binding.rangeIndex != noIndex {
				panic(fmt.Sprintf("hcldecode: more than one field is tagged %q,%s", name, tagKindLabelRange))
			}
			binding.rangeIndex = i
		}
	}

	for name, binding := range bindings {
		if binding.valueIndex == noIndex {
			panic(fmt.Sprintf(
				"hcldecode: found a %q,%s field but no matching %q,%s field",
				name, tagKindLabelRange, name, tagKindLabel,
			))
		}
	}

	if len(labels) > labelCount {
		for i := labelCount; i < len(labels); i++ {
			diags = append(diags, &hcl.Diagnostic{
				Severity: hcl.DiagError,
				Summary:  "Extraneous label for block",
				Detail:   fmt.Sprintf("This block type accepts at most %d label(s).", labelCount),
				Subject:  &labelRanges[i],
			})
		}
		return diags
	}

	for i := len(labels); i < labelCount; i++ {
		var labelName string
		for name, b := range bindings {
			if b.labelIndex == i {
				labelName = name
				break
			}
		}
		diags = append(diags, &hcl.Diagnostic{
			Severity: hcl.DiagError,
			Summary:  fmt.Sprintf("Missing %s for block", labelName),
			Detail:   fmt.Sprintf("A label is required here for the %q label.", labelName),
			Subject:  &block.DefRange,
		})
	}

	if diags.HasErrors() {
		return diags
	}

	for _, binding := range bindings {
		v.Field(binding.valueIndex).SetString(labels[binding.labelIndex])

		if binding.rangeIndex != noIndex {
			v.Field(binding.rangeIndex).Set(reflect.ValueOf(labelRanges[binding.labelIndex]))
		}
	}

	return diags
}
