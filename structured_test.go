package puna

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/rivory/puna/grammar"
)

const personSchema = `{
  "type": "object",
  "properties": {
    "name": {"type": "string"},
    "age": {"type": "integer"},
    "tags": {"type": "array", "items": {"type": "string"}, "maxItems": 3},
    "kind": {"enum": ["cat", "dog"]}
  },
  "required": ["name", "age", "kind"]
}`

func TestJSONSchemaOutputIsValid(t *testing.T) {
	m := testModel(t, smol)
	for seed := uint32(1); seed <= 3; seed++ {
		s := seed
		text, last, err := Collect(m.Generate(context.Background(), "Here is a person as JSON: ",
			Options{MaxTokens: 200, Seed: &s, JSONSchema: personSchema}))
		if err != nil {
			t.Fatal(err)
		}
		if last.Finish != FinishStop {
			t.Fatalf("seed %d: finish = %q, want stop (output %q)", seed, last.Finish, text)
		}
		var v struct {
			Name string   `json:"name"`
			Age  *int     `json:"age"`
			Tags []string `json:"tags"`
			Kind string   `json:"kind"`
		}
		dec := json.NewDecoder(strings.NewReader(text))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&v); err != nil {
			t.Fatalf("seed %d: invalid JSON %q: %v", seed, text, err)
		}
		if v.Age == nil || (v.Kind != "cat" && v.Kind != "dog") || len(v.Tags) > 3 {
			t.Fatalf("seed %d: JSON does not satisfy the schema: %q", seed, text)
		}
	}
}

func TestRawGrammar(t *testing.T) {
	m := testModel(t, smol)
	text, last, err := Collect(m.Generate(context.Background(), "Answer yes or no: is the sky blue? ",
		Options{MaxTokens: 10, Grammar: `root ::= "yes" | "no"`}))
	if err != nil {
		t.Fatal(err)
	}
	if text != "yes" && text != "no" {
		t.Fatalf("output %q not allowed by the grammar", text)
	}
	if last.Finish != FinishStop {
		t.Fatalf("finish = %q", last.Finish)
	}
}

func TestGenericJSONGrammar(t *testing.T) {
	m := testModel(t, smol)
	seed := uint32(5)
	text, _, err := Collect(m.Generate(context.Background(), "A JSON object describing a book: ",
		Options{MaxTokens: 300, Seed: &seed, Grammar: grammar.JSON}))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid([]byte(strings.TrimSpace(text))) {
		t.Fatalf("not valid JSON: %q", text)
	}
}

func TestStructuredOutputInChat(t *testing.T) {
	m := testModel(t, smol)
	c, err := m.NewChat(ChatConfig{ContextSize: 1024, Options: Options{MaxTokens: 200, JSONSchema: personSchema}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for i := 0; i < 2; i++ { // a second turn must start a fresh grammar
		text, _, err := Collect(c.Send(context.Background(), "Describe a pet as JSON."))
		if err != nil {
			t.Fatal(err)
		}
		if !json.Valid([]byte(text)) {
			t.Fatalf("turn %d: not valid JSON: %q", i, text)
		}
	}
}

func TestStructuredOptionErrors(t *testing.T) {
	m := testModel(t, smol)
	cases := map[string]Options{
		"both set":           {Grammar: `root ::= "a"`, JSONSchema: `{"type":"string"}`},
		"bad grammar":        {Grammar: `this is not gbnf`},
		"unsupported schema": {JSONSchema: `{"allOf":[]}`},
		"bad schema":         {JSONSchema: `{`},
	}
	for name, o := range cases {
		o.MaxTokens = 4
		_, _, err := Collect(m.Generate(context.Background(), "x", o))
		if err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	_, _, err := Collect(m.Generate(context.Background(), "x", Options{JSONSchema: `{"pattern":"a"}`}))
	if !errors.Is(err, grammar.ErrUnsupported) {
		t.Errorf("err = %v, want grammar.ErrUnsupported", err)
	}
}
