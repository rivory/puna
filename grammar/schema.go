package grammar

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ErrUnsupported is returned (wrapped) for schema constructs that cannot be turned into a
// grammar. puna refuses them instead of silently producing output that breaks the schema.
var ErrUnsupported = errors.New("grammar: unsupported JSON Schema construct")

// FromJSONSchema converts a JSON Schema document into a GBNF grammar whose root rule only
// accepts JSON that is valid for the schema.
//
// Supported: type (including type lists), enum, const, properties with required (output keeps
// the property order of the schema; properties not declared are not allowed unless
// additionalProperties is true or a schema), items, minItems, maxItems, minLength, maxLength,
// anyOf, oneOf, local $ref into $defs or definitions (also recursive), and boolean schemas.
//
// Refused with ErrUnsupported: allOf, not, if/then/else, pattern, patternProperties,
// dependentRequired and friends, and $ref to anything but a local definition.
//
// Accepted but NOT enforced (the generated JSON may violate them, validate the result if they
// matter): minimum, maximum, exclusiveMinimum, exclusiveMaximum, multipleOf, format,
// uniqueItems, minProperties, maxProperties. Annotations (title, description, default,
// examples, $schema, $id) are ignored.
func FromJSONSchema(schema string) (string, error) {
	root, err := parseOrdered(schema)
	if err != nil {
		return "", fmt.Errorf("grammar: invalid JSON Schema: %w", err)
	}
	c := &converter{root: root, rules: map[string]string{}, order: nil}
	name, err := c.visit(root, "root")
	if err != nil {
		return "", err
	}
	if name != "root" {
		c.add("root", name)
	}
	var sb strings.Builder
	sb.WriteString("root ::= " + c.rules["root"] + "\n")
	var rest []string
	for _, n := range c.order {
		if n != "root" {
			rest = append(rest, n)
		}
	}
	sort.Strings(rest)
	for _, n := range rest {
		sb.WriteString(n + " ::= " + c.rules[n] + "\n")
	}
	return sb.String(), nil
}

type converter struct {
	root  any
	rules map[string]string
	order []string
	refs  map[string]string // $ref -> rule name (set before visiting, so recursion terminates)
}

// add registers a rule and returns its name; a body that already exists under another name
// is not duplicated for the fixed primitive rules (they are added by name).
func (c *converter) add(name, body string) string {
	if _, ok := c.rules[name]; !ok {
		c.order = append(c.order, name)
	}
	c.rules[name] = body
	return name
}

var nameRe = regexp.MustCompile(`[^a-zA-Z0-9-]+`)

func (c *converter) unique(base string) string {
	base = strings.Trim(nameRe.ReplaceAllString(base, "-"), "-")
	if base == "" {
		base = "r"
	}
	name := base
	for i := 2; ; i++ {
		if _, taken := c.rules[name]; !taken {
			return name
		}
		name = base + "-" + strconv.Itoa(i)
	}
}

// primitives: shared, added on first use.
// A single optional space keeps output compact and bounds the whitespace a model can emit
// after the final value (long runs of blanks waste tokens).
const wsRule = `| " "`

func (c *converter) space() string { return c.add("space", wsRule) }

func (c *converter) prim(kind string) string {
	sp := c.space()
	switch kind {
	case "string":
		c.add("char", `[^"\\\x7F\x00-\x1F] | [\\] ( ["\\bfnrt] | "u" [0-9a-fA-F]{4} )`)
		return c.add("string", `"\"" char* "\"" `+sp)
	case "number":
		return c.add("number", `( "-"? ( [0-9] | [1-9] [0-9]{0,15} ) ) ( "." [0-9]+ )? ( [eE] [-+]? [0-9]+ )? `+sp)
	case "integer":
		return c.add("integer", `( "-"? ( [0-9] | [1-9] [0-9]{0,15} ) ) `+sp)
	case "boolean":
		return c.add("boolean", `( "true" | "false" ) `+sp)
	case "null":
		return c.add("null", `"null" `+sp)
	case "value":
		for _, k := range []string{"string", "number", "boolean", "null"} {
			c.prim(k)
		}
		c.add("value", "object | array | string | number | boolean | null")
		c.add("object", `"{" `+sp+` ( string ":" `+sp+` value ( "," `+sp+` string ":" `+sp+` value )* )? "}" `+sp)
		c.add("array", `"[" `+sp+` ( value ( "," `+sp+` value )* )? "]" `+sp)
		return "value"
	case "object", "array":
		c.prim("value")
		return kind
	}
	panic("unknown primitive " + kind)
}

func lit(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	return `"` + r.Replace(s) + `"`
}

// jsonLit is the GBNF literal that matches the JSON encoding of v.
func jsonLit(v any) (string, error) {
	var b []byte
	var err error
	switch x := v.(type) {
	case json.Number:
		b = []byte(x.String())
	case *object, []any:
		return "", fmt.Errorf("%w: enum/const values must be scalars", ErrUnsupported)
	default:
		b, err = json.Marshal(x)
	}
	if err != nil {
		return "", err
	}
	return lit(string(b)), nil
}

var unsupportedKeys = []string{"allOf", "not", "if", "then", "else", "pattern", "patternProperties",
	"dependentRequired", "dependentSchemas", "propertyNames", "unevaluatedProperties", "contains",
	"$dynamicRef", "$recursiveRef"}

func (c *converter) visit(schema any, name string) (string, error) {
	switch s := schema.(type) {
	case bool:
		if s {
			return c.prim("value"), nil
		}
		return "", fmt.Errorf("%w: the schema 'false' allows nothing", ErrUnsupported)
	case *object:
		return c.visitObject(s, name)
	}
	return "", fmt.Errorf("grammar: schema at %q must be an object or a boolean", name)
}

func (c *converter) visitObject(s *object, name string) (string, error) {
	for _, k := range unsupportedKeys {
		if _, ok := s.get(k); ok {
			return "", fmt.Errorf("%w: %q (at %s)", ErrUnsupported, k, name)
		}
	}
	if ref, ok := s.get("$ref"); ok {
		return c.visitRef(ref, name)
	}
	if e, ok := s.get("enum"); ok {
		return c.visitEnum(e, name)
	}
	if v, ok := s.get("const"); ok {
		l, err := jsonLit(v)
		if err != nil {
			return "", err
		}
		return c.add(c.unique(name), l+" "+c.space()), nil
	}
	for _, key := range []string{"oneOf", "anyOf"} {
		if alts, ok := s.get(key); ok {
			list, ok := alts.([]any)
			if !ok || len(list) == 0 {
				return "", fmt.Errorf("grammar: %q at %s must be a non-empty array", key, name)
			}
			var names []string
			for i, a := range list {
				n, err := c.visit(a, fmt.Sprintf("%s-%d", name, i))
				if err != nil {
					return "", err
				}
				names = append(names, n)
			}
			return c.add(c.unique(name), strings.Join(names, " | ")), nil
		}
	}
	t, hasType := s.get("type")
	if !hasType {
		if _, ok := s.get("properties"); ok {
			t = "object"
		} else if _, ok := s.get("items"); ok {
			t = "array"
		} else {
			return c.prim("value"), nil
		}
	}
	if list, ok := t.([]any); ok { // type: ["string", "null"]
		var names []string
		for _, ti := range list {
			clone := &object{keys: s.keys, vals: map[string]any{}}
			for k, v := range s.vals {
				clone.vals[k] = v
			}
			clone.vals["type"] = ti
			n, err := c.visitObject(clone, name+"-"+fmt.Sprint(ti))
			if err != nil {
				return "", err
			}
			names = append(names, n)
		}
		return c.add(c.unique(name), strings.Join(names, " | ")), nil
	}
	switch t {
	case "string":
		return c.visitString(s, name)
	case "number", "integer", "boolean", "null":
		return c.prim(t.(string)), nil
	case "array":
		return c.visitArray(s, name)
	case "object":
		return c.visitObjectType(s, name)
	}
	return "", fmt.Errorf("%w: type %v (at %s)", ErrUnsupported, t, name)
}

func (c *converter) visitRef(ref any, name string) (string, error) {
	r, ok := ref.(string)
	if !ok {
		return "", fmt.Errorf("grammar: $ref at %s must be a string", name)
	}
	if n, ok := c.refs[r]; ok {
		return n, nil
	}
	var target any
	found := false
	for _, prefix := range []string{"#/$defs/", "#/definitions/"} {
		if rest, ok := strings.CutPrefix(r, prefix); ok && !strings.Contains(rest, "/") {
			holder := prefix[2 : len(prefix)-1] // "$defs" or "definitions"
			if rootObj, ok := c.root.(*object); ok {
				if defs, ok := rootObj.get(holder); ok {
					if d, ok := defs.(*object); ok {
						target, found = d.get(rest)
					}
				}
			}
		}
	}
	if r == "#" {
		target, found = c.root, true
	}
	if !found {
		return "", fmt.Errorf("%w: $ref %q (only local #/$defs/... references are supported)", ErrUnsupported, r)
	}
	if c.refs == nil {
		c.refs = map[string]string{}
	}
	n := c.unique("ref-" + r)
	c.refs[r] = n
	c.add(n, "") // placeholder so recursion terminates
	body, err := c.visit(target, n+"-body")
	if err != nil {
		return "", err
	}
	c.add(n, body)
	return n, nil
}

func (c *converter) visitEnum(e any, name string) (string, error) {
	list, ok := e.([]any)
	if !ok || len(list) == 0 {
		return "", fmt.Errorf("grammar: enum at %s must be a non-empty array", name)
	}
	var alts []string
	for _, v := range list {
		l, err := jsonLit(v)
		if err != nil {
			return "", err
		}
		alts = append(alts, l)
	}
	return c.add(c.unique(name), "( "+strings.Join(alts, " | ")+" ) "+c.space()), nil
}

func intOf(s *object, key string) (int, bool) {
	v, ok := s.get(key)
	if !ok {
		return 0, false
	}
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil || i < 0 {
		return 0, false
	}
	return int(i), true
}

func (c *converter) visitString(s *object, name string) (string, error) {
	lo, hasLo := intOf(s, "minLength")
	hi, hasHi := intOf(s, "maxLength")
	if !hasLo && !hasHi {
		return c.prim("string"), nil
	}
	c.prim("string")
	rep := "*"
	switch {
	case hasLo && hasHi:
		rep = fmt.Sprintf("{%d,%d}", lo, hi)
	case hasLo:
		rep = fmt.Sprintf("{%d,}", lo)
	default:
		rep = fmt.Sprintf("{0,%d}", hi)
	}
	return c.add(c.unique(name), `"\"" char`+rep+` "\"" `+c.space()), nil
}

func (c *converter) visitArray(s *object, name string) (string, error) {
	items, hasItems := s.get("items")
	lo, _ := intOf(s, "minItems")
	hi, hasHi := intOf(s, "maxItems")
	if !hasItems && lo == 0 && !hasHi {
		return c.prim("array"), nil
	}
	var item string
	if hasItems {
		n, err := c.visit(items, name+"-item")
		if err != nil {
			return "", err
		}
		item = n
	} else {
		item = c.prim("value")
	}
	sp := c.space()
	if hasHi && hi < lo {
		return "", fmt.Errorf("grammar: maxItems %d is below minItems %d at %s", hi, lo, name)
	}
	var seq string // the items, without brackets
	more := `"," ` + sp + ` ` + item
	switch {
	case hasHi && hi == 0:
		seq = ""
	case lo == 0 && !hasHi:
		seq = "( " + item + " ( " + more + " )* )?"
	case lo == 0:
		seq = fmt.Sprintf("( %s ( %s ){0,%d} )?", item, more, hi-1)
	case !hasHi:
		seq = fmt.Sprintf("%s ( %s ){%d,}", item, more, lo-1)
	default:
		seq = fmt.Sprintf("%s ( %s ){%d,%d}", item, more, lo-1, hi-1)
	}
	return c.add(c.unique(name), `"[" `+sp+` `+seq+` "]" `+sp), nil
}

func (c *converter) visitObjectType(s *object, name string) (string, error) {
	sp := c.space()
	propsV, hasProps := s.get("properties")
	props, _ := propsV.(*object)
	addl, hasAddl := s.get("additionalProperties")
	if !hasProps || len(props.keys) == 0 {
		switch a := addl.(type) {
		case *object: // map<string, T>
			v, err := c.visit(a, name+"-value")
			if err != nil {
				return "", err
			}
			str := c.prim("string")
			kv := str + ` ":" ` + sp + ` ` + v
			return c.add(c.unique(name), `"{" `+sp+` ( `+kv+` ( "," `+sp+` `+kv+` )* )? "}" `+sp), nil
		case bool:
			if !a && hasAddl {
				return c.add(c.unique(name), `"{" `+sp+` "}" `+sp), nil
			}
		}
		return c.prim("object"), nil
	}
	required := map[string]bool{}
	if r, ok := s.get("required"); ok {
		list, ok := r.([]any)
		if !ok {
			return "", fmt.Errorf("grammar: required at %s must be an array", name)
		}
		for _, k := range list {
			ks, _ := k.(string)
			if _, declared := props.get(ks); !declared {
				return "", fmt.Errorf("%w: required property %q is not declared in properties (at %s)", ErrUnsupported, ks, name)
			}
			required[ks] = true
		}
	}
	kv := map[string]string{}
	for _, k := range props.keys {
		v, _ := props.get(k)
		rule, err := c.visit(v, name+"-"+k)
		if err != nil {
			return "", err
		}
		kl, _ := jsonLit(k)
		kv[k] = kl + " " + sp + ` ":" ` + sp + " " + rule
	}
	var req, opt []string
	for _, k := range props.keys {
		if required[k] {
			req = append(req, k)
		} else {
			opt = append(opt, k)
		}
	}
	var parts []string
	for i, k := range req {
		if i > 0 {
			parts = append(parts, `"," `+sp)
		}
		parts = append(parts, kv[k])
	}
	if len(req) > 0 {
		for _, k := range opt {
			parts = append(parts, `( "," `+sp+` `+kv[k]+` )?`)
		}
	} else if len(opt) > 0 {
		// no required property: the first one present must not start with a comma
		var alts []string
		for i, k := range opt {
			alt := kv[k]
			for _, later := range opt[i+1:] {
				alt += ` ( "," ` + sp + ` ` + kv[later] + ` )?`
			}
			alts = append(alts, alt)
		}
		parts = append(parts, "( "+strings.Join(alts, " | ")+" )?")
	}
	return c.add(c.unique(name), `"{" `+sp+` `+strings.Join(parts, " ")+` "}" `+sp), nil
}
