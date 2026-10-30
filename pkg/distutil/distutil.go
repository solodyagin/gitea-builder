//go:build tools

package distutil

import (
	"fmt"
	"regexp"
	"runtime"
	"strings"

	"github.com/samber/lo"
)

type Builder struct {
	Env       map[string]string
	Tags      []string
	Constants map[string]string
	LDFlags   []string
	Output    string
	Target    string
}

func NewBuilder() *Builder {
	b := &Builder{}
	b.Env = map[string]string{
		"GOOS":   runtime.GOOS,
		"GOARCH": runtime.GOARCH,
	}
	b.Tags = []string{}
	b.Constants = map[string]string{}
	b.LDFlags = []string{"-s", "-w"}
	return b
}

// Run
func (b *Builder) Run() error {
	constants := make([]string, 0, len(b.Constants))
	for k, v := range b.Constants {
		constants = append(constants, fmt.Sprintf(`-X '%s=%s'`, k, v))
	}
	regex := regexp.MustCompile(`^-X\s+\'.*=.*\'$`)
	b.LDFlags = append(lo.Filter(b.LDFlags, func(item string, index int) bool { return !regex.MatchString(item) }), constants...)

	tags := []string{}
	if len(b.Tags) > 0 {
		tags = []string{"-tags", strings.Join(b.Tags, ",")}
	}

	ldflags := []string{}
	if len(b.LDFlags) > 0 {
		ldflags = []string{"-ldflags", strings.Join(b.LDFlags, " ")}
	}

	output := b.Output
	// if b.Env["GOOS"] == "windows" {
	// 	output += ".exe"
	// }

	args := []string{}
	args = append(args, "build")
	args = append(args, "-trimpath")
	args = append(args, tags...)
	args = append(args, ldflags...)
	args = append(args, "-o", output)
	args = append(args, b.Target)

	return Exec("", b.Env, "go", args...)
}
