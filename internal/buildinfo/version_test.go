package buildinfo

import (
	"runtime/debug"
	"testing"
)

func TestResolve(t *testing.T) {
	for _, test := range []struct {
		name     string
		embedded string
		info     *debug.BuildInfo
		want     string
	}{
		{"embedded", "v1.2.0-0-g1234567", nil, "v1.2.0-0-g1234567"},
		{"no metadata", "", nil, "dev"},
		{"empty metadata", "", &debug.BuildInfo{}, "dev"},
		{"revision", "", &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "123456789abcdef"}}}, "1234567"},
		{"dirty", "", &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "123456789abcdef"}, {Key: "vcs.modified", Value: "true"}}}, "1234567-dirty"},
		{"embedded precedence", "v2", &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "123456789"}}}, "v2"},
		{"modified without revision", "", &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.modified", Value: "true"}}}, "dev"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := resolve(test.embedded, test.info); got != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
}
