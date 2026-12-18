package transform

import "fmt"

// Arguments configures prometheus.alertmanager.transform.
type Arguments struct {
	Template                 string `alloy:"template,attr"`
	RemoveSpecialCharacters  bool   `alloy:"remove_special_characters,attr,optional"`
	AllowedSpecialCharacters string `alloy:"allowed_special_characters,attr,optional"`
	Compact                  bool   `alloy:"compact,attr,optional"`
}

// Validate implements syntax.Validator.
func (args *Arguments) Validate() error {
	if args.Template == "" {
		return fmt.Errorf("template must not be empty")
	}
	if args.AllowedSpecialCharacters != "" && !args.RemoveSpecialCharacters {
		return fmt.Errorf("allowed_special_characters requires remove_special_characters to be true")
	}
	for _, r := range args.AllowedSpecialCharacters {
		if (r >= 0x00 && r <= 0x1F) || r == 0x7F {
			return fmt.Errorf("allowed_special_characters must not contain ASCII control character %q (0x%02X)", r, r)
		}
	}
	return nil
}
