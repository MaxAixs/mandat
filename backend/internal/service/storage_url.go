package service

import (
	"net/url"
	"strings"
)

// ownedKey extracts the storage key of objectURL when it lies under prefix at one of baseURLs.
// Unsafe key shapes never qualify.
func ownedKey(objectURL string, prefix string, baseURLs []string) (string, bool) {
	key, ok := storageKey(objectURL, baseURLs)
	if !ok || !strings.HasPrefix(key, prefix) || strings.Contains(key, "..") {
		return "", false
	}

	return key, true
}

// storedKey is the key an upload ended up under: the storage may change the requested one,
// and its URL tells which. A URL outside baseURLs leaves the requested key.
func storedKey(objectURL string, requested string, baseURLs []string) string {
	if key, ok := storageKey(objectURL, baseURLs); ok {
		return key
	}

	return requested
}

// storageKey cuts the key out of objectURL when it points under one of baseURLs.
func storageKey(objectURL string, baseURLs []string) (string, bool) {
	for _, base := range baseURLs {
		if base == "" {
			continue
		}
		escaped, ok := strings.CutPrefix(objectURL, strings.TrimRight(base, "/")+"/")
		if !ok {
			continue
		}
		key, err := url.PathUnescape(escaped)

		return key, err == nil && key != ""
	}

	return "", false
}
