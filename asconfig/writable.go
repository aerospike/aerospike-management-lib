package asconfig

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

var (
	errUnwritable     = errors.New("a config file can't have this")
	errServerReply    = errors.New("unexpected reply from the server")
	errDuplicateIndex = errors.New("two items have the same place in a list")
)

// CheckConfFile returns an error if a config file, aerospike.conf, can't have
// what is in cfg. A config file ends a value at the end of the line, and has no way
// to quote.
func (cfg *AsConfig) CheckConfFile() error {
	vErrs := unwritable(cfg.baseConf)
	if len(vErrs) == 0 {
		return nil
	}

	errs := make([]error, len(vErrs))
	for i, vErr := range vErrs {
		errs[i] = fmt.Errorf("%w: %s: %s", errUnwritable, vErr.Field, vErr.Description)
	}

	return errors.Join(errs...)
}

// unwritable returns what a config file can't have. The errors leave out the
// values.
func unwritable(flatConf *Conf) []*ValidationErr {
	var vErrs []*ValidationErr

	for _, key := range sortKeys(*flatConf) {
		name := lastPart(key)

		for _, value := range stringsIn((*flatConf)[key]) {
			problem := valueProblem(name, value)
			if name == KeyName {
				problem = nameProblem(value)
			}

			if problem != "" {
				vErrs = append(vErrs, unwritableErr(key, problem))
			}
		}

		if problem := keyProblem(name); problem != "" {
			vErrs = append(vErrs, unwritableErr(key, problem))
		}
	}

	return vErrs
}

func unwritableErr(key, problem string) *ValidationErr {
	// The key can have the name that is the problem in it.
	if strings.ContainsFunc(key, unicode.IsControl) {
		key = strconv.Quote(key)
	}

	return &ValidationErr{ErrType: "not_in_config_file", Context: key, Field: key, Description: problem}
}

func stringsIn(value any) []string {
	switch v := value.(type) {
	case string:
		return []string{v}
	case []string:
		return v
	default:
		return nil
	}
}

// lastPart is the part of a flat key after its last separator that isn't within
// the name of a section, which has brackets around it.
func lastPart(key string) string {
	if i := strings.LastIndexByte(key, SectionNameEndChar); i >= 0 {
		key = key[i+1:]
	}

	return BaseKey(key)
}

// nameProblem returns what keeps name from being the name of a section, such as
// a namespace, in a config file.
func nameProblem(name string) string {
	switch {
	case name == "":
		return "the name is empty"
	case strings.ContainsFunc(name, unicode.IsSpace):
		return "the name has a space or a line break"
	case strings.ContainsAny(name, "{}"):
		return "the name has a curly bracket"
	default:
		return textProblem(name)
	}
}

func valueProblem(key, value string) string {
	isList, _ := isListField(key)
	isDelimited, _ := isDelimitedStringField(key)

	// A list can have several words in a line, as in a device and its shadow.
	if !isList && !isDelimited && strings.ContainsFunc(value, unicode.IsSpace) {
		return "the value has a space or a line break"
	}

	// These start and end sections.
	if value == "}" || strings.HasSuffix(value, "{") {
		return "the value ends in a curly bracket"
	}

	return textProblem(value)
}

func keyProblem(key string) string {
	if key == keyIndex {
		return ""
	}

	if strings.ContainsFunc(key, unicode.IsSpace) {
		return "the name of the setting has a space or a line break"
	}

	return textProblem(key)
}

func textProblem(text string) string {
	switch {
	// A tab separates words like a space does, and is refused where that is.
	case strings.ContainsFunc(text, func(r rune) bool { return r != '\t' && unicode.IsControl(r) }):
		return "a line break or another control character"
	case strings.Contains(text, "#"):
		return "a '#', which starts a comment"
	default:
		return ""
	}
}
