package mailaddr

import "testing"

func TestParse(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"Abc@FlashMail.pro", "abc@flashmail.pro", true},
		{" <a.b+c_d-e@flashmail.pro> ", "a.b+c_d-e@flashmail.pro", true},
		{"abc@flashmail.pro.", "abc@flashmail.pro", true},
		{"abc", "", false},
		{"a@b@flashmail.pro", "", false},
		{".abc@flashmail.pro", "", false},
		{"abc.@flashmail.pro", "", false},
		{"a..b@flashmail.pro", "", false},
		{"ab c@flashmail.pro", "", false},
		{"abc@localhost", "", false},
		{"abc@-x.pro", "", false},
		{"Ünï@flashmail.pro", "", false},
	}
	for _, c := range cases {
		got, _, _, ok := Parse(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("Parse(%q) = %q, %v; muốn %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestParseAllowed(t *testing.T) {
	d := Domains{"flashmail.pro"}
	if a, ok, dok := d.ParseAllowed("Hello"); !ok || !dok || a != "hello@flashmail.pro" {
		t.Fatalf("local trần: %q %v %v", a, ok, dok)
	}
	if _, ok, dok := d.ParseAllowed("x@gmail.com"); !ok || dok {
		t.Fatalf("domain lạ phải bị từ chối: %v %v", ok, dok)
	}
	if _, ok, _ := d.ParseAllowed("x y"); ok {
		t.Fatal("địa chỉ sai phải trả ok=false")
	}
}
