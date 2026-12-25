package tools

import (
	"strings"
	"testing"
)

func TestIsValidEmail(t *testing.T) {
	valid := []string{
		"user@example.com",
		"first.last@sub.example.co.uk",
		"user+tag@example.io",
		"user_name-1@my-domain.com",
		"UPPER@EXAMPLE.COM",
	}
	invalid := []string{
		"",
		`"<a href='https://webhook.site/x?l=F1' target='_blank'>DV.NET ROOT: password reset - verify</a><img src='https://webhook.site/x?l=F1' width='1'><!--"@euploading.com`,
		`"quoted"@example.com`,
		"<script>@example.com",
		"user@<b>example</b>.com",
		"Name <user@example.com>",
		"user name@example.com",
		".user@example.com",
		"user.@example.com",
		"us..er@example.com",
		"user@example",
		"user@-example.com",
		"user@example.c",
		"user@@example.com",
		"user@[127.0.0.1]",
		"{{{x}}}@example.com",
		"user\r\nBcc: x@example.com@example.com",
		strings.Repeat("a", 65) + "@example.com",
		"a@" + strings.Repeat("b", 250) + ".com",
	}

	for _, e := range valid {
		if !IsValidEmail(e) {
			t.Errorf("expected valid: %q", e)
		}
	}
	for _, e := range invalid {
		if IsValidEmail(e) {
			t.Errorf("expected invalid: %q", e)
		}
	}
}

func TestStructValidatorUsesStrictEmail(t *testing.T) {
	type req struct {
		Email string `json:"email" validate:"required,email"`
	}
	v := DefaultStructValidator()

	if err := v.Validate(&req{Email: "user@example.com"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	err := v.Validate(&req{Email: `"<a href='x'>x</a><!--"@euploading.com`})
	if err == nil {
		t.Fatal("expected validation error for quoted HTML local part")
	}
	if !strings.Contains(err.Error(), "email must be a valid email address") {
		t.Fatalf("unexpected message: %v", err)
	}
}
