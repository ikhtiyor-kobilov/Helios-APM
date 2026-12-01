package rum

import (
	"strings"
	"testing"
)

func TestNewKeyHasTheShapeTheCollectorChecks(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		k, err := NewKey()
		if err != nil {
			t.Fatal(err)
		}
		if !LooksLikeKey(k) {
			t.Fatalf("NewKey() = %q does not look like a key", k)
		}
		if seen[k] {
			t.Fatalf("NewKey() repeated %q", k)
		}
		seen[k] = true
	}
	for _, bad := range []string{"", "hrum_", "hrum_short", "hk_" + strings.Repeat("a", 24), "hrum_" + strings.Repeat("-", 24)} {
		if LooksLikeKey(bad) {
			t.Errorf("LooksLikeKey(%q) = true", bad)
		}
	}
}

func TestNormalize(t *testing.T) {
	a := App{Name: "  shop-web ", Platform: PlatformWeb,
		AllowedOrigins: []string{"https://Shop.Example.com/", "https://shop.example.com:443", "", "http://localhost:5173"}}
	if err := a.Normalize(); err != nil {
		t.Fatal(err)
	}
	if a.Name != "shop-web" || a.SampleRate != 1 {
		t.Fatalf("got %+v", a)
	}
	if strings.Join(a.AllowedOrigins, ",") != "https://shop.example.com,http://localhost:5173" {
		t.Fatalf("origins = %v", a.AllowedOrigins)
	}

	phone := App{Name: "shop-android", Platform: PlatformAndroid, AllowedOrigins: []string{"https://x.example"}, SampleRate: 0.5}
	if err := phone.Normalize(); err != nil || len(phone.AllowedOrigins) != 0 || phone.SampleRate != 0.5 {
		t.Fatalf("phone = %+v, %v; a phone sends no Origin, so its list is dropped", phone, err)
	}

	for name, bad := range map[string]App{
		"no name":          {Platform: PlatformWeb},
		"name with space":  {Name: "my shop", Platform: PlatformWeb},
		"unknown platform": {Name: "x", Platform: "desktop"},
		"rate above one":   {Name: "x", Platform: PlatformWeb, SampleRate: 1.5},
		"negative rate":    {Name: "x", Platform: PlatformWeb, SampleRate: -0.1},
		"origin with path": {Name: "x", Platform: PlatformWeb, AllowedOrigins: []string{"https://x.example/app"}},
		"not an origin":    {Name: "x", Platform: PlatformWeb, AllowedOrigins: []string{"x.example"}},
		"console on phone": {Name: "x", Platform: PlatformIOS, Console: true},
	} {
		if err := bad.Normalize(); err == nil {
			t.Errorf("%s: accepted %+v", name, bad)
		}
	}
}

func TestOriginAllowed(t *testing.T) {
	open := App{}
	if !open.OriginAllowed("https://anything.example") {
		t.Error("an app with no list must accept any origin")
	}
	shut := App{AllowedOrigins: []string{"https://shop.example.com"}}
	if !shut.OriginAllowed("https://shop.example.com") || !shut.OriginAllowed("https://SHOP.example.com") {
		t.Error("the listed origin was refused")
	}
	if shut.OriginAllowed("https://evil.example") || shut.OriginAllowed("http://shop.example.com") {
		t.Error("an unlisted origin was accepted")
	}
	if !shut.OriginAllowed("") {
		t.Error("a request without Origin (a phone) was refused")
	}
}
