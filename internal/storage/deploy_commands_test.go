package storage

import (
	"testing"
	"time"
)

func TestValidateDeployCommands(t *testing.T) {
	for _, test := range []struct {
		name, prepare, rollback string
		timeout                 int
		auto, valid             bool
	}{
		{name: "legacy", valid: true},
		{name: "paired", prepare: "./prepare", rollback: "./undo", auto: true, valid: true},
		{name: "minimum", prepare: "./prepare", rollback: "./undo", timeout: 1, auto: true, valid: true},
		{name: "maximum", timeout: 3600, valid: true},
		{name: "missing compensation", prepare: "./prepare", auto: true},
		{name: "missing preparation", rollback: "./undo", auto: true},
		{name: "without recovery", prepare: "./prepare", rollback: "./undo"},
		{name: "whitespace compensation", prepare: "./prepare", rollback: " \n", auto: true},
		{name: "NUL", prepare: "\x00", rollback: "undo", auto: true},
		{name: "negative timeout", timeout: -1},
		{name: "too long", timeout: 3601},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateDeployCommands(test.prepare, test.rollback, test.timeout, test.auto)
			if (err == nil) != test.valid {
				t.Fatal(err)
			}
		})
	}
	if CommandTimeout(0) != 300*time.Second || CommandTimeout(42) != 42*time.Second {
		t.Fatal("incorrect timeout default")
	}
}
