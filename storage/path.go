package storage

import (
	"fmt"
	"path"
	"strings"
)

// CleanPath validates and normalizes a relative storage object path, rejecting
// backslashes and any parent directory traversal segments.
func CleanPath(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if strings.Contains(trimmed, "\\") {
		return "", fmt.Errorf("storage path contains invalid separator: %s", value)
	}
	trimmed = strings.TrimPrefix(trimmed, "/")
	if trimmed == "" || trimmed == "." {
		return "", fmt.Errorf("storage path is required")
	}
	if hasParentSegment(trimmed) {
		return "", fmt.Errorf("storage path escapes root: %s", value)
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == "" {
		return "", fmt.Errorf("storage path is required")
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") || strings.HasSuffix(cleaned, "/..") {
		return "", fmt.Errorf("storage path escapes root: %s", value)
	}
	return cleaned, nil
}

func cleanPath(value string) (string, error) {
	return CleanPath(value)
}

func hasParentSegment(value string) bool {
	for _, part := range strings.Split(value, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

func joinPath(prefix string, name string) (string, error) {
	cleaned, err := CleanPath(name)
	if err != nil {
		return "", err
	}
	prefix = CleanPrefix(prefix)
	if prefix == "" {
		return cleaned, nil
	}
	return path.Join(prefix, cleaned), nil
}

// CleanPrefix normalizes a storage prefix, returning empty string if invalid or
// containing backslashes or parent directory traversal segments.
func CleanPrefix(value string) string {
	trimmed := strings.TrimSpace(value)
	if strings.Contains(trimmed, "\\") {
		return ""
	}
	trimmed = strings.Trim(trimmed, "/")
	if trimmed == "" || trimmed == "." || hasParentSegment(trimmed) {
		return ""
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") || strings.HasSuffix(cleaned, "/..") {
		return ""
	}
	return cleaned
}

func cleanPrefix(value string) string {
	return CleanPrefix(value)
}

func cleanURLPrefix(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "/" {
		return ""
	}
	return "/" + strings.Trim(strings.ReplaceAll(value, "\\", "/"), "/")
}

func cleanDomain(value string) string {
	return strings.TrimRight(strings.TrimSpace(value), "/")
}

// JoinURL joins a domain and URL path segments.
func JoinURL(domain string, parts ...string) string {
	domain = cleanDomain(domain)
	var clean []string
	for _, part := range parts {
		part = strings.Trim(strings.ReplaceAll(part, "\\", "/"), "/")
		if part != "" {
			clean = append(clean, part)
		}
	}
	joined := strings.Join(clean, "/")
	if domain == "" {
		if joined == "" {
			return "/"
		}
		return "/" + joined
	}
	if joined == "" {
		return domain
	}
	return domain + "/" + joined
}

func joinURL(domain string, parts ...string) string {
	return JoinURL(domain, parts...)
}
