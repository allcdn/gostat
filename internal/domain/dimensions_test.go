package domain

import "testing"

func TestCanonicalHost(t *testing.T) {
	tests := map[string]string{
		"https://80sys.net/www.qpg5.net":      "80sys.net",
		"http://Example.COM:8080/path?from=1": "example.com",
		"//example.com/path":                  "example.com",
		"example.com/path":                    "example.com",
		"example.com:8443/path":               "example.com",
		"example.com.":                        "example.com",
		"":                                    "",
	}
	for input, want := range tests {
		if got := CanonicalHost(input); got != want {
			t.Errorf("CanonicalHost(%q) = %q, want %q", input, got, want)
		}
	}
}
