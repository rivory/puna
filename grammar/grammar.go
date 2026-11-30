// Package grammar builds GBNF grammars that constrain a model's output, most usefully from a
// JSON Schema. Pass the result in puna.Options.Grammar, or give the schema straight to
// puna.Options.JSONSchema. It uses only the standard library.
package grammar

// JSON is a grammar for any JSON value (an object or array at the top level), with at most one
// space between tokens, so the output is compact and the model cannot stall on blanks.
const JSON = `root ::= object | array
value ::= object | array | string | number | boolean | null
object ::= "{" ws ( string ":" ws value ( "," ws string ":" ws value )* )? "}" ws
array ::= "[" ws ( value ( "," ws value )* )? "]" ws
string ::= "\"" char* "\"" ws
char ::= [^"\\\x7F\x00-\x1F] | [\\] ( ["\\bfnrt] | "u" [0-9a-fA-F]{4} )
number ::= ( "-"? ( [0-9] | [1-9] [0-9]{0,15} ) ) ( "." [0-9]+ )? ( [eE] [-+]? [0-9]+ )? ws
boolean ::= ( "true" | "false" ) ws
null ::= "null" ws
ws ::= | " "
`
