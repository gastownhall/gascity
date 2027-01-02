package api

import (
	"encoding/json"

	"github.com/danielgtaylor/huma/v2"
)

// optionalNullableString is a string body field that tells an omitted field
// from an explicit null, which a *string cannot do. PATCH bodies use it where
// null means "remove the value" and an empty string is a value of its own.
type optionalNullableString struct {
	set   bool
	value *string
}

// UnmarshalJSON implements json.Unmarshaler. It is called only when the field
// is present, for null too.
func (o *optionalNullableString) UnmarshalJSON(data []byte) error {
	o.set = true
	return json.Unmarshal(data, &o.value)
}

// Schema implements huma.SchemaProvider.
func (optionalNullableString) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{Type: huma.TypeString, Nullable: true}
}

// update returns the value in the form of the config editor's updates: nil when
// the field was omitted, else a pointer to the value, which is nil for null.
func (o optionalNullableString) update() **string {
	if !o.set {
		return nil
	}
	return &o.value
}
