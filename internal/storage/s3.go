package storage

import (
	"errors"
	"strings"
)

// Prefixes are relative S3 keys, not filesystem paths.
func ValidateS3Prefix(prefix string) error {
	if strings.HasPrefix(prefix, "/") || strings.ContainsAny(prefix, "\\\x00\r\n") {
		return errors.New("S3 prefix must be relative without backslashes or control characters")
	}
	for part := range strings.SplitSeq(prefix, "/") {
		if part == "." || part == ".." {
			return errors.New("S3 prefix cannot contain dot segments")
		}
	}
	if len(prefix) > 512 {
		return errors.New("S3 prefix is too long")
	}
	return nil
}
