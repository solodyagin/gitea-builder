package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
)

// projectRoles принимает стандартный объект ролей Zitadel и его документированное представление массивом; пустые назначения не дают прав.
func projectRoles(raw json.RawMessage) ([]string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, nil
	}
	var objects []map[string]map[string]string
	if raw[0] == '{' {
		var object map[string]map[string]string
		if err := json.Unmarshal(raw, &object); err != nil {
			return nil, err
		}
		objects = append(objects, object)
	} else if raw[0] == '[' {
		if err := json.Unmarshal(raw, &objects); err != nil {
			return nil, err
		}
	} else {
		return nil, errors.New("invalid project roles")
	}
	keys := map[string]bool{}
	for _, object := range objects {
		if object == nil {
			return nil, errors.New("null role object")
		}
		for key, organizations := range object {
			if key == "" || organizations == nil {
				return nil, errors.New("empty project role")
			}
			for organization, domain := range organizations {
				if organization == "" || domain == "" {
					return nil, errors.New("empty role organization")
				}
				keys[key] = true
			}
		}
	}
	roles := make([]string, 0, len(keys))
	for key := range keys {
		roles = append(roles, key)
	}
	sort.Strings(roles)
	return roles, nil
}
