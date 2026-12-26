package ui

import "testing"

func TestValidateExternalURL(t *testing.T) {
	t.Parallel()

	valid := []string{
		"https://modelai.website",
		"https://github.com/Abdullah-Hamad-Almousa/MAIClock",
		"http://example.com/path",
	}
	for _, raw := range valid {
		if _, err := ValidateExternalURL(raw); err != nil {
			t.Errorf("ValidateExternalURL(%q) unexpected error = %v", raw, err)
		}
	}

	invalid := []string{
		"",
		"   ",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"/relative/path",
		"https://",
	}
	for _, raw := range invalid {
		if _, err := ValidateExternalURL(raw); err == nil {
			t.Errorf("ValidateExternalURL(%q) expected error, got nil", raw)
		}
	}
}
