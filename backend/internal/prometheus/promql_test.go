package prometheus

import "testing"

func TestMatchersEscapeValues(t *testing.T) {
	for got, want := range map[string]string{
		Equal("node", `pve"} or up{a="\`):         `node="pve\"} or up{a=\"\\"`,
		Equal("node", "a\nb"):                     `node="a\nb"`,
		AnyOf("name", []string{"a.b", `.*|x"}`}):  `name=~"a\\.b|\\.\\*\\|x\"\\}"`,
		AnyOf("id", []string{"qemu/1", "node/n"}): `id=~"qemu/1|node/n"`,
	} {
		if got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestParseSelector(t *testing.T) {
	for in, want := range map[string]string{
		"":                              "",
		"{}":                            "",
		`job="pve"`:                     `job="pve"`,
		`{ job = "a,b}" , site!="x", }`: `job="a,b}",site!="x"`,
		`instance=~"pve-.*",c!~"a\"b"`:  `instance=~"pve-.*",c!~"a\"b"`,
	} {
		if got, err := ParseSelector(in); err != nil || got != want {
			t.Errorf("%q: got %q, %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"job=pve", `job="pve"} or up{`, `{job="pve"`, `job="a" site="b"`, `__name__="up"`, `job=~"("`, "job='pve'", `job="a\q"`,
	} {
		if got, err := ParseSelector(in); err == nil {
			t.Errorf("%q: accepted as %q", in, got)
		}
	}
}
