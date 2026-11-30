package grammar

import (
	"errors"
	"strings"
	"testing"
)

func mustConvert(t *testing.T, schema string) string {
	t.Helper()
	g, err := FromJSONSchema(schema)
	if err != nil {
		t.Fatalf("FromJSONSchema(%s): %v", schema, err)
	}
	if !strings.HasPrefix(g, "root ::= ") {
		t.Fatalf("grammar must start with the root rule:\n%s", g)
	}
	return g
}

func TestPrimitivesAndRoot(t *testing.T) {
	for typ, want := range map[string]string{"string": "string ::=", "integer": "integer ::=", "number": "number ::=", "boolean": "boolean ::=", "null": "null ::="} {
		g := mustConvert(t, `{"type":"`+typ+`"}`)
		if !strings.Contains(g, want) || !strings.Contains(g, "root ::= "+typ) {
			t.Errorf("%s: unexpected grammar:\n%s", typ, g)
		}
	}
}

func TestObjectKeepsPropertyOrderAndRequired(t *testing.T) {
	g := mustConvert(t, `{"type":"object","properties":{"zeta":{"type":"string"},"alpha":{"type":"integer"},"mid":{"type":"boolean"}},"required":["zeta","alpha"]}`)
	root := strings.SplitN(g, "\n", 2)[0]
	iz, ia, im := strings.Index(root, `\"zeta\"`), strings.Index(root, `\"alpha\"`), strings.Index(root, `\"mid\"`)
	if !(iz >= 0 && iz < ia && ia < im) {
		t.Fatalf("properties not in schema order (zeta %d, alpha %d, mid %d):\n%s", iz, ia, im, root)
	}
	if !strings.Contains(root, `( "," space "\"mid\"`) {
		t.Errorf("optional property should be wrapped in an optional group:\n%s", root)
	}
}

func TestAllOptionalHasNoLeadingComma(t *testing.T) {
	g := mustConvert(t, `{"type":"object","properties":{"a":{"type":"string"},"b":{"type":"string"}}}`)
	root := strings.SplitN(g, "\n", 2)[0]
	if strings.Contains(root, `"{" space ( ","`) {
		t.Errorf("first optional property must not start with a comma:\n%s", root)
	}
}

func TestEnumConstAndTypeList(t *testing.T) {
	g := mustConvert(t, `{"enum":["red","green",3,true,null]}`)
	for _, want := range []string{`"\"red\""`, `"\"green\""`, `"3"`, `"true"`, `"null"`} {
		if !strings.Contains(g, want) {
			t.Errorf("enum grammar missing %s:\n%s", want, g)
		}
	}
	if g := mustConvert(t, `{"const":"x"}`); !strings.Contains(g, `"\"x\""`) {
		t.Errorf("const: %s", g)
	}
	g = mustConvert(t, `{"type":["string","null"]}`)
	if !strings.Contains(g, "string") || !strings.Contains(g, "null") {
		t.Errorf("type list: %s", g)
	}
}

func TestArrays(t *testing.T) {
	g := mustConvert(t, `{"type":"array","items":{"type":"integer"},"minItems":2,"maxItems":4}`)
	if !strings.Contains(g, "{1,3}") {
		t.Errorf("min 2 max 4 should repeat the tail {1,3}:\n%s", g)
	}
	g = mustConvert(t, `{"type":"array","items":{"type":"string"},"minItems":1}`)
	if !strings.Contains(g, "{0,}") {
		t.Errorf("min 1 unbounded:\n%s", g)
	}
	if _, err := FromJSONSchema(`{"type":"array","minItems":3,"maxItems":1}`); err == nil {
		t.Error("maxItems below minItems should fail")
	}
}

func TestStringLengthBounds(t *testing.T) {
	g := mustConvert(t, `{"type":"string","minLength":2,"maxLength":5}`)
	if !strings.Contains(g, "char{2,5}") {
		t.Errorf("length bounds:\n%s", g)
	}
}

func TestRefsAndRecursion(t *testing.T) {
	g := mustConvert(t, `{"$defs":{"node":{"type":"object","properties":{"value":{"type":"integer"},"next":{"$ref":"#/$defs/node"}},"required":["value"]}},"$ref":"#/$defs/node"}`)
	if !strings.Contains(g, "ref-") {
		t.Fatalf("expected a ref rule:\n%s", g)
	}
	// every rule referenced must be defined
	checkDefined(t, g)
}

func TestAdditionalProperties(t *testing.T) {
	g := mustConvert(t, `{"type":"object","additionalProperties":{"type":"integer"}}`)
	if !strings.Contains(g, "integer") {
		t.Errorf("map of integers:\n%s", g)
	}
	g = mustConvert(t, `{"type":"object","additionalProperties":false}`)
	if !strings.Contains(strings.SplitN(g, "\n", 2)[0], `"{" space "}"`) {
		t.Errorf("empty object only:\n%s", g)
	}
}

func TestUnsupportedIsRefused(t *testing.T) {
	for _, s := range []string{
		`{"allOf":[{"type":"string"}]}`,
		`{"type":"string","pattern":"^a+$"}`,
		`{"not":{"type":"string"}}`,
		`{"$ref":"https://example.com/schema.json"}`,
		`{"$ref":"#/$defs/missing"}`,
		`false`,
		`{"type":"object","properties":{"a":{"type":"string"}},"required":["b"]}`,
		`{"type":"weird"}`,
	} {
		if _, err := FromJSONSchema(s); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: err = %v, want ErrUnsupported", s, err)
		}
	}
	if _, err := FromJSONSchema(`{not json`); err == nil || errors.Is(err, ErrUnsupported) {
		t.Errorf("invalid JSON should be a plain error, got %v", err)
	}
}

func TestUnenforcedKeywordsAreAccepted(t *testing.T) {
	mustConvert(t, `{"type":"integer","minimum":1,"maximum":10,"multipleOf":1,"format":"int32","title":"x","description":"y"}`)
}

// checkDefined verifies that each rule name used on a right-hand side is defined.
func checkDefined(t *testing.T, g string) {
	t.Helper()
	defined := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(g), "\n") {
		name, _, ok := strings.Cut(line, " ::= ")
		if !ok {
			t.Fatalf("bad rule line %q", line)
		}
		defined[name] = true
	}
	for _, line := range strings.Split(strings.TrimSpace(g), "\n") {
		_, body, _ := strings.Cut(line, " ::= ")
		inQuote, inClass := false, false
		var word strings.Builder
		flush := func() {
			w := word.String()
			word.Reset()
			if w == "" || strings.ContainsAny(w[:1], "0123456789{|(),*+?") {
				return
			}
			if !defined[w] {
				t.Errorf("undefined rule %q in line %q", w, line)
			}
		}
		for i := 0; i < len(body); i++ {
			ch := body[i]
			switch {
			case inQuote:
				if ch == '\\' {
					i++
				} else if ch == '"' {
					inQuote = false
				}
			case inClass:
				if ch == '\\' {
					i++
				} else if ch == ']' {
					inClass = false
				}
			case ch == '"':
				flush()
				inQuote = true
			case ch == '[':
				flush()
				inClass = true
			case ch == ' ' || strings.ContainsRune("(){}|*+?,", rune(ch)):
				flush()
			default:
				word.WriteByte(ch)
			}
		}
		flush()
	}
}

func TestJSONConstantParsesAsRules(t *testing.T) {
	checkDefined(t, JSON)
}
