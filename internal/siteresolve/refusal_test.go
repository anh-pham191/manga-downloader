package siteresolve

import (
	"testing"

	"github.com/anhpham/downloader/internal/registry"
)

// The cookie is for the source site only: a 403 anywhere else is that
// site's refusal. The zero value keeps the source's behaviour.
func TestFor_ForbiddenPerKind(t *testing.T) {
	for kind, want := range map[Kind]ForbiddenPolicy{"": ForbiddenExpiry, KindSource: ForbiddenExpiry, KindMadara: ForbiddenRefusal} {
		a, err := For(kind, nopFetcher{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if a.Forbidden != want {
			t.Errorf("For(%q).Forbidden = %v, want %v", kind, a.Forbidden, want)
		}
	}
	if (Adapter{}).Forbidden != ForbiddenExpiry {
		t.Fatal("zero Adapter must read a 403 as cookie expiry")
	}
}

func TestKnown(t *testing.T) {
	const u = "https://example.com/manga/sample-manga/"
	reg, err := registry.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reg.Upsert("m", u)
	reg.SetKind("m", "madara")
	reg.Upsert("s", u+"s")

	cases := []struct {
		reg      *registry.Registry
		name, u  string
		want     Kind
		wantKnow bool
	}{
		{reg, "m", u, KindMadara, true},
		{reg, "s", u + "s", KindSource, true},
		{reg, "m", u + "other", "", false},
		{reg, "missing", u, "", false},
		{nil, "m", u, "", false},
	}
	for _, c := range cases {
		got, ok := Known(c.reg, c.name, c.u)
		if ok != c.wantKnow || (ok && got != c.want) {
			t.Errorf("Known(%q, %q) = %q, %v; want %q, %v", c.name, c.u, got, ok, c.want, c.wantKnow)
		}
	}
}
