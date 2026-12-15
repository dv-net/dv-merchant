package tools

import (
	"net/mail"
	"regexp"
	"strings"

	"github.com/go-playground/validator/v10"
)

const maxEmailLength = 254

// emailRegex accepts only plain "dot-atom" addresses with a conservative character set.
// The built-in go-playground "email" rule follows RFC 5322 and accepts quoted local parts
// such as `"<a href='https://evil'>click</a><!--"@example.com`, which allows HTML
// injection into emails, admin panels, and other places that render user emails.
var emailRegex = regexp.MustCompile(
	`^[A-Za-z0-9_%+-]+(?:\.[A-Za-z0-9_%+-]+)*` + // local part: no quotes, no leading/trailing/double dots
		`@` +
		`(?:[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)+` + // domain labels
		`[A-Za-z]{2,63}$`, // TLD
)

// IsValidEmail reports whether s is a plain email address that is safe to store and render.
func IsValidEmail(s string) bool {
	if len(s) == 0 || len(s) > maxEmailLength {
		return false
	}
	if !emailRegex.MatchString(s) {
		return false
	}
	if at := strings.LastIndexByte(s, '@'); at > 64 {
		return false
	}
	addr, err := mail.ParseAddress(s)
	return err == nil && addr.Name == "" && addr.Address == s
}

func validateEmail(fl validator.FieldLevel) bool {
	s, ok := fl.Field().Interface().(string)
	if !ok {
		return false
	}
	return IsValidEmail(s)
}
