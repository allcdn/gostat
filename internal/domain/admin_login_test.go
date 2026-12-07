package domain

import "testing"

func TestNormalizeAdminLoginSuffix(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		want   string
		hasErr bool
	}{
		{name: "empty", input: "", want: ""},
		{name: "valid", input: "manage-7f3k", want: "manage-7f3k"},
		{name: "trim", input: "  secure_entry  ", want: "secure_entry"},
		{name: "too short", input: "abc", hasErr: true},
		{name: "too long", input: "abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvw", hasErr: true},
		{name: "slash", input: "manage/entry", hasErr: true},
		{name: "space", input: "manage entry", hasErr: true},
		{name: "unicode", input: "后台入口", hasErr: true},
		{name: "reserved settings", input: "settings", hasErr: true},
		{name: "reserved login", input: "login", hasErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := NormalizeAdminLoginSuffix(test.input)
			if (err != nil) != test.hasErr {
				t.Fatalf("NormalizeAdminLoginSuffix(%q) error = %v, wantErr %t", test.input, err, test.hasErr)
			}
			if got != test.want {
				t.Fatalf("NormalizeAdminLoginSuffix(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}

func TestAdminLoginPath(t *testing.T) {
	if got := AdminLoginPath(""); got != "/login" {
		t.Fatalf("default login path = %q", got)
	}
	if got := AdminLoginPath("manage-7f3k"); got != "/manage-7f3k" {
		t.Fatalf("custom login path = %q", got)
	}
}
