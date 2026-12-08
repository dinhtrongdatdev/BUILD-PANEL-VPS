package redisd

import (
	"strings"
	"testing"
)

func TestUsers(t *testing.T) {
	u := User{Name: "shop", Prefix: "shop:", Password: strings.Repeat("a1B", 10)}
	if err := u.Validate(); err != nil {
		t.Fatal(err)
	}
	out := renderUsers([]User{u, {Name: "default", Prefix: "x:", Password: u.Password}, {Name: "bad name", Prefix: "x", Password: u.Password}})
	if strings.Count(out, "\n") != 1 {
		t.Fatalf("only the valid user may be rendered:\n%s", out)
	}
	for _, want := range []string{"user shop on #", "~shop:*", "&shop:*", "-@admin", "-@dangerous", "+info"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
	if strings.Contains(out, u.Password) {
		t.Fatal("the password itself must never reach the configuration")
	}
	for _, bad := range []User{
		{Name: "shop", Prefix: "*", Password: u.Password},
		{Name: "shop", Prefix: "a b", Password: u.Password},
		{Name: "shop", Prefix: "shop:", Password: "short"},
		{Name: "Shop", Prefix: "shop:", Password: u.Password},
	} {
		if bad.Validate() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if err := ValidCustom("user evil on nopass ~* +@all"); err == nil {
		t.Fatal("a user line in the extra settings was accepted")
	}
	if !strings.HasPrefix(u.URL(), "redis://shop:") {
		t.Fatal(u.URL())
	}
}
