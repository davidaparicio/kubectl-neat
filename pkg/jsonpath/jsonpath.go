// Package jsonpath builds paths for gjson and sjson
package jsonpath

import (
	"strings"

	"github.com/tidwall/gjson"
)

// Join adds an object key to a path, escaping the characters that have a meaning in gjson and sjson paths
func Join(path, key string) string {
	escaped := gjson.Escape(key)
	if strings.HasPrefix(escaped, ":") { // sjson drops a leading colon
		escaped = `\` + escaped
	}
	if path == "" {
		return escaped
	}
	return path + "." + escaped
}
