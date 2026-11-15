package server

import "testing"

func TestParseCfgPassword(t *testing.T) {
	cases := []struct {
		name, content, want string
	}{
		{"plain", "hostname = \"x\";\npassword = \"secret\";\n", "secret"},
		{"empty", `password = "";`, ""},
		{"missing", `hostname = "x";`, ""},
		{"indented with comment", "\t password   =  \"abc\" ; // join\n", "abc"},
		{"case of the key does not matter", `Password = "abc";`, "abc"},
		// A double quote inside a config string is written twice.
		{"doubled quote", `password = "say ""hi""";`, `say "hi"`},
		{"semicolon inside the string", `password = "a;b";`, "a;b"},
		{"backslash is an ordinary character", `password = "a\b";`, `a\b`},
		{"passwordAdmin is another key", "passwordAdmin = \"admin\";\npassword = \"join\";\n", "join"},
	}
	for _, c := range cases {
		if got := parseCfgPassword(c.content); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
