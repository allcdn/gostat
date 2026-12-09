package analytics

import (
	"errors"
	"net/url"
	"testing"
)

func TestRegistrableDomain(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"https://www.example.com/path", "example.com"},
		{"api.example.com", "example.com"},
		{"example.com", "example.com"},
		{"shop.example.com.cn", "example.com.cn"},
		{"a.b.example.co.uk", "example.co.uk"},
		{"localhost", "localhost"},
		{"127.0.0.1", "127.0.0.1"},
		{"2001:db8::1", "2001:db8::1"},
		{"https://[2001:0db8::1]:8443/legacy", "2001:db8::1"},
		{"https://2001:db8::1", "2001:db8::1"},
		{"//Foo.Example.Co.Uk.:8080/path", "example.co.uk"},
		{"a.tenant.github.io", "tenant.github.io"},
		{"github.io", "github.io"},
		{"", ""},
	}
	for _, test := range tests {
		host, _ := domainHost(test.input)
		if got := registrableDomain(host); got != test.want {
			t.Errorf("registrableDomain(%q)=%q, want %q", test.input, got, test.want)
		}
	}
}

func TestNormalizeDomainRootRejectsURLParts(t *testing.T) {
	for _, value := range []string{"https://example.com/path", "example.com/path", "example.com?x=1", "example.com\x00", "u@example.com", "example.com:80", "[2001:db8::1]:8080", "example..com", "*.example.com"} {
		if _, err := normalizeDomainRoot(value); !errors.Is(err, ErrInvalidFilter) {
			t.Errorf("normalizeDomainRoot(%q) error=%v, want ErrInvalidFilter", value, err)
		}
	}
	got, err := normalizeDomainRoot("www.example.com.cn")
	if err != nil {
		t.Fatal(err)
	}
	if got != "example.com.cn" {
		t.Fatalf("normalizeDomainRoot root=%q, want example.com.cn", got)
	}
}

func TestDomainHostDisplayURL(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"http://Api.Example.Com.:80/p?q", "http://api.example.com"},
		{"//[2001:db8::a]:443/p", "https://[2001:db8::a]"},
		{"https://2001:db8::10/old", "https://[2001:db8::10]"},
		{"localhost:8080/path", "https://localhost"},
		{"example.com/path?next=https://other.test/page", "https://example.com"},
	} {
		host, scheme := domainHost(tc.raw)
		got := domainURL(scheme, host)
		u, err := url.Parse(got)
		if err != nil || got != tc.want || u.Hostname() != host || u.Port() != "" {
			t.Errorf("%q -> %q, host=%q, err=%v", tc.raw, got, host, err)
		}
	}
}
