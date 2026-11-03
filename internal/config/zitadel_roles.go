package config

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// UnmarshalYAML запрещает удалённую карту ролей, не раскрывая её содержимое.
func (settings *Zitadel) UnmarshalYAML(node *yaml.Node) error {
	var fields map[string]yaml.Node
	if err := node.Decode(&fields); err != nil {
		return err
	}
	if _, present := fields["role_mapping"]; present {
		return fmt.Errorf("zitadel.role_mapping was removed: assign admin, developer or viewer roles in Zitadel and remove role_mapping")
	}
	type plain Zitadel
	return node.Decode((*plain)(settings))
}
