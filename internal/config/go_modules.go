package config

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

// ValidateGoModuleSettings проверяет настройки Go без раскрытия значений в ошибках; credentials в URL запрещены.
func ValidateGoModuleSettings(proxy, noProxy, noSumDB string) error {
	for name, value := range map[string]string{"go_proxy": proxy, "go_no_proxy": noProxy, "go_no_sum_db": noSumDB} {
		if strings.ContainsFunc(value, unicode.IsControl) {
			return fmt.Errorf("%s must not contain control characters", name)
		}
	}
	if proxy == "" {
		return nil
	}
	// Split сохраняет пустые элементы: повторные и крайние разделители являются ошибкой.
	for _, entry := range strings.Split(strings.ReplaceAll(proxy, "|", ","), ",") {
		if entry == "direct" || entry == "off" {
			continue
		}
		endpoint, err := url.Parse(entry)
		if err != nil || endpoint.Hostname() == "" || endpoint.User != nil ||
			(endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
			strings.ContainsAny(entry, "?#") || strings.ContainsFunc(entry, unicode.IsSpace) {
			return fmt.Errorf("go_proxy must contain HTTP(S) URLs without credentials, query or fragment, or direct/off, separated by commas or pipes")
		}
	}
	return nil
}
