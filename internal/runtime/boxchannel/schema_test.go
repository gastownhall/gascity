package boxchannel

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/invopop/jsonschema"
	validator "github.com/santhosh-tekuri/jsonschema/v6"
)

var updateChannelSchema = flag.Bool("update-channel-schema", false, "update the channel wire and settings schemas")

// Reflect every member of the production typed sum. Adding a frame to the sum
// or changing any reachable wire field changes the expected schema bytes.
func reflectedControlSchema(t *testing.T) []byte {
	t.Helper()
	schema := &jsonschema.Schema{Version: jsonschema.Version, Definitions: jsonschema.Definitions{}}
	typ := reflect.TypeFor[controlFrame]()
	for i := range typ.NumField() {
		member := new(jsonschema.Reflector).ReflectFromType(typ.Field(i).Type)
		for name, definition := range member.Definitions {
			schema.Definitions[name] = definition
		}
		schema.AnyOf = append(schema.AnyOf, &jsonschema.Schema{Ref: member.Ref})
	}
	data, err := json.MarshalIndent(schema, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(data, '\n')
}

func compiledControlSchema(t *testing.T) *validator.Schema {
	t.Helper()
	data, err := os.ReadFile("testdata/control-schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var document any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	const location = "https://example.invalid/gc-box-v1.schema.json"
	compiler := validator.NewCompiler()
	compiler.AssertContent()
	if err := compiler.AddResource(location, document); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile(location)
	if err != nil {
		t.Fatal(err)
	}
	return schema
}

func TestEncodedControlFramesValidateAgainstSchema(t *testing.T) {
	schema := compiledControlSchema(t)
	for _, test := range controlFramesForTest() {
		t.Run(test.name, func(t *testing.T) {
			wire, err := encodeControl(test.frame)
			if err != nil {
				t.Fatal(err)
			}
			var document any
			decoder := json.NewDecoder(bytes.NewReader(wire))
			decoder.UseNumber()
			if err := decoder.Decode(&document); err != nil {
				t.Fatalf("control encoder did not emit JSON: %v", err)
			}
			if err := schema.Validate(document); err != nil {
				t.Fatalf("encoded %s violates the checked wire schema: %v", test.name, err)
			}
		})
	}
}

func TestControlSchemaRejectsInvalidWireFields(t *testing.T) {
	schema := compiledControlSchema(t)
	for _, input := range []string{
		`{"id":"not-an-integer","op":"exec","args":{}}`,
		`{"id":1,"exit":0,"out":"not base64!"}`,
		`{"event":"untrusted-new-frame"}`,
		`{"nonce_h":7,"proof_h":"AA=="}`,
		`{"id":1,"op":"exec","args":{"argv":false}}`,
	} {
		var document any
		if err := json.Unmarshal([]byte(input), &document); err != nil {
			t.Fatal(err)
		}
		if err := schema.Validate(document); err == nil {
			t.Errorf("checked schema accepted malformed frame %s", input)
		}
	}
}

func TestControlSchemaInSync(t *testing.T) {
	checkChannelSchema(t, "control-schema.json", reflectedControlSchema(t))
}

func TestBoxSettingsSchemaInSync(t *testing.T) {
	data, err := json.MarshalIndent(jsonschema.Reflect(boxSettings{}), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	checkChannelSchema(t, "box-settings-schema.json", append(data, '\n'))
}

func TestProtocolSchemaInSync(t *testing.T) {
	data, err := json.MarshalIndent(jsonschema.Reflect(protocolDeclaration{}), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	checkChannelSchema(t, "protocol-schema.json", append(data, '\n'))
}

func checkChannelSchema(t *testing.T, filename string, generated []byte) {
	t.Helper()
	path := filepath.Join("testdata", filename)
	if *updateChannelSchema {
		if root := os.Getenv("GC_TEST_REPO_ROOT"); root != "" {
			path = filepath.Join(root, "internal/runtime/boxchannel", path)
		}
		if err := os.WriteFile(path, generated, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	checked, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(checked, generated) {
		t.Fatalf("%s differs from production types; regenerate with bazel run //internal/runtime/boxchannel:boxchannel_test -- -test.run='^Test(Control|BoxSettings|Protocol)SchemaInSync$' -update-channel-schema", filename)
	}
}
