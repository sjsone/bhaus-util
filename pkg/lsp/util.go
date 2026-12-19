package lsp

// BuiltInTypes is the canonical set of built-in BHaus types.
// Used by hover, completion and definition handlers to skip lookups
// for types that have no user-defined definition.
var BuiltInTypes = map[string]bool{
	"String": true, "Integer": true, "Float": true, "Boolean": true, "Character": true,
	"UnsignedInteger": true, "UnsignedFloat": true,
	"Array": true, "Iterable": true, "Bits": true,
	"Unknown": true, "True": true, "False": true,
}

// IsBuiltInType checks if a word is a built-in BHaus type.
func IsBuiltInType(word string) bool {
	return BuiltInTypes[word]
}
