package usecase

import (
	"net/mail"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

type validator map[string]string

func (v validator) err() error {
	if len(v) == 0 {
		return nil
	}
	return &ValidationError{Fields: v}
}

func (v validator) name(field, value string) string {
	trimmed := strings.TrimSpace(value)
	length := utf8.RuneCountInString(trimmed)
	if !utf8.ValidString(trimmed) || length < 1 || length > 100 || strings.ContainsFunc(trimmed, unicode.IsControl) {
		v[field] = "Use 1–100 characters without control characters."
	}
	return trimmed
}

func (v validator) slug(field, value string) {
	if len(value) < 3 || len(value) > 63 || !slugPattern.MatchString(value) {
		v[field] = "Use 3–63 lowercase letters, digits, or single hyphens."
	}
}

func (v validator) email(field, value string) string {
	trimmed := strings.TrimSpace(value)
	// ASCII is checked before lowercasing, which can fold non-ASCII into ASCII.
	ok := len(trimmed) <= 254 && strings.Count(trimmed, "@") == 1 &&
		!strings.ContainsFunc(trimmed, func(r rune) bool { return r <= ' ' || r >= 0x7f })
	normalized := strings.ToLower(trimmed)
	if ok {
		address, err := mail.ParseAddress(normalized)
		ok = err == nil && address.Name == "" && address.Address == normalized
	}
	if !ok {
		v[field] = "Enter a valid email address."
	}
	return normalized
}

func (v validator) password(field, value string) {
	if !utf8.ValidString(value) || len(value) < 12 || len(value) > 128 {
		v[field] = "Use 12–128 bytes."
	}
}
