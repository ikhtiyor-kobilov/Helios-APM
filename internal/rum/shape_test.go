package rum

import "testing"

func TestMaskRoute(t *testing.T) {
	for in, want := range map[string]string{
		"":                                    "/",
		"/":                                   "/",
		"/orders/1842":                        "/orders/{id}",
		"/orders/1842/items/7f3c9a0e2b1d4c55": "/orders/{id}/items/{id}",
		"/u/3fa85f64-5717-4562-b3fc-2c963f66afa6/profile": "/u/{id}/profile",
		"/blog/summer-sale-2026":                          "/blog/summer-sale-2026",
		"/search?q=secret#top":                            "/search",
		"/assets/index-D7zvQ9LB.js":                       "/assets/index-D7zvQ9LB.js",
		"/t/a1b2c3d4e5f6a7b8c9d0e1f2":                     "/t/{id}",
	} {
		if got := MaskRoute(in); got != want {
			t.Errorf("MaskRoute(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFirstFrame(t *testing.T) {
	for stack, want := range map[string]string{
		"TypeError: x is undefined\n    at add (https://shop.example/assets/index-D7zvQ9LB.js:1:2345)\n    at b (x.js:2:3)": "https://shop.example/assets/index-D7zvQ9LB.js:1",
		"add@https://shop.example/assets/index.js:12:5\n":                                                                   "https://shop.example/assets/index.js:12",
		"java.lang.IllegalStateException: boom\n\tat com.shop.Cart.add(Cart.java:42)\n":                                     "Cart.java:42",
		"0  Shop  0x0000000100a1b2c4 Cart.add + 120 (Cart.swift:42)":                                                        "Cart.swift:42",
		// An inline script: the location is the page, with a port and no extension.
		"ReferenceError: f is not defined\n    at http://localhost:5555/orders/1842:21:9": "http://localhost:5555/orders/1842:21",
		// A versioned script: where it happened is the file, not its query.
		"TypeError: x\n    at f (https://shop.example/app.js?v=3&t=secret:4:7)": "https://shop.example/app.js:4",
		"no frames here": "",
	} {
		if got := FirstFrame(stack); got != want {
			t.Errorf("FirstFrame(%q) = %q, want %q", stack, got, want)
		}
	}
}

func TestFingerprintGroupsTheSameErrorAcrossUsersAndBuilds(t *testing.T) {
	a := Fingerprint("TypeError", "Cannot read properties of undefined (reading 'id')",
		"TypeError\n    at f (https://shop.example/assets/index-D7zvQ9LB.js:1:2345)")
	b := Fingerprint("TypeError", "Cannot read properties of undefined (reading 'id')",
		"TypeError\n    at f (https://shop.example/assets/index-Bx81kQ0a.js:1:9876)")
	if a != b {
		t.Error("a new build's bundle name split one error into two groups")
	}
	c := Fingerprint("TypeError", "Cannot read properties of undefined (reading 'name')",
		"TypeError\n    at f (https://shop.example/assets/index-D7zvQ9LB.js:1:2345)")
	if a == c {
		t.Error("two different properties were grouped as one error")
	}
	d := Fingerprint("Error", "order 1842 failed for 'ali@example.com'", "")
	e := Fingerprint("Error", "order 99 failed for 'vali@example.com'", "")
	if d != e {
		t.Error("numbers and addresses split one error into many")
	}
}

func TestParseUserAgent(t *testing.T) {
	for ua, want := range map[string]UserAgent{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36": {
			Browser: "Chrome", BrowserVersion: "131", OS: "Windows", OSVersion: "10.0", DeviceType: "desktop"},
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0": {
			Browser: "Edge", BrowserVersion: "131", OS: "Windows", OSVersion: "10.0", DeviceType: "desktop"},
		"Mozilla/5.0 (Linux; Android 14; SM-A546E) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/26.0 Chrome/122.0.0.0 Mobile Safari/537.36": {
			Browser: "Samsung Internet", BrowserVersion: "26", OS: "Android", OSVersion: "14", DeviceType: "mobile"},
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1": {
			Browser: "Safari", BrowserVersion: "18", OS: "iOS", OSVersion: "18", DeviceType: "mobile"},
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 YaBrowser/24.12.0.0 Safari/537.36": {
			Browser: "Yandex", BrowserVersion: "24", OS: "macOS", OSVersion: "10.15", DeviceType: "desktop"},
		"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0": {
			Browser: "Firefox", BrowserVersion: "133", OS: "Linux", DeviceType: "desktop"},
		"Mozilla/5.0 (Linux; Android 13; Pixel Tablet) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36": {
			Browser: "Chrome", BrowserVersion: "131", OS: "Android", OSVersion: "13", DeviceType: "tablet"},
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) HeadlessChrome/131.0.0.0 Safari/537.36": {
			Browser: "Chrome", BrowserVersion: "131", OS: "Linux", DeviceType: "bot"},
		"": {},
	} {
		if got := ParseUserAgent(ua); got != want {
			t.Errorf("ParseUserAgent(%q)\n got %+v\nwant %+v", ua, got, want)
		}
	}
}

func TestScrubURLs(t *testing.T) {
	for in, want := range map[string]string{
		"Failed to fetch https://api.shop.example/orders?token=secret#x":           "Failed to fetch https://api.shop.example/orders",
		"    at f (https://shop.example/app.js?v=3&t=secret:4:7)":                  "    at f (https://shop.example/app.js:4:7)",
		"f@https://shop.example/app.js#frag:12:5\ng@https://shop.example/b.js:1:2": "f@https://shop.example/app.js:12:5\ng@https://shop.example/b.js:1:2",
		"GET https://ali:hunter2@shop.example/a?q=1":                               "GET https://shop.example/a",
		"no address here":                  "no address here",
		"https://shop.example/orders/1842": "https://shop.example/orders/1842",
	} {
		if got := ScrubURLs(in); got != want {
			t.Errorf("ScrubURLs(%q) = %q, want %q", in, got, want)
		}
	}
}
