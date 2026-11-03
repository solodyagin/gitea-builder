package storage

import "testing"

func TestBuiltinRoles(t *testing.T) {
	for _, test := range []struct {
		role           string
		valid, develop bool
	}{
		{"viewer", true, false},
		{"developer", true, true},
		{"admin", true, true},
		{"operator", false, false},
		{"", false, false},
		{"ADMIN", false, false},
	} {
		if ValidRole(test.role) != test.valid || CanDevelop(test.role) != test.develop {
			t.Fatal(test)
		}
	}
	for _, test := range []struct {
		keys     []string
		expected string
	}{
		{nil, ""},
		{[]string{"operator", "unknown"}, ""},
		{[]string{"viewer"}, "viewer"},
		{[]string{"developer"}, "developer"},
		{[]string{"admin", "developer", "viewer"}, "admin"},
		{[]string{"viewer", "unknown", "developer"}, "developer"},
	} {
		role, allowed := HighestRole(test.keys)
		if role != test.expected || allowed != (test.expected != "") {
			t.Fatal(test, role, allowed)
		}
	}
}
