package hcldecode

import "strings"

const (
	tagKindAttr       = "attr"
	tagKindBlock      = "block"
	tagKindLabel      = "label"
	tagKindLabelRange = "label_range"
	tagKindRemain     = "remain"
	tagKindBody       = "body"
	tagKindOptional   = "optional"
)

func splitTag(tag string) (name, kind string) {
	if tag == "" {
		return "", ""
	}
	before, after, ok := strings.Cut(tag, ",")
	if !ok {
		return tag, tagKindAttr
	}
	return before, after
}
