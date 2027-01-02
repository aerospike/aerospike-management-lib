package asconfig

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

var (
	errUnwritable     = errors.New("a config file can't have this")
	errNamespaceName  = errors.New("the name of a namespace has a character that causes trouble")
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

// textErrs returns what validation refuses in the names and values of a config,
// apart from the schema.
func textErrs(flatConf *Conf) []*ValidationErr {
	vErrs := namespaceNameErrs(flatConf)
	named := len(vErrs)

	for _, vErr := range unwritable(flatConf) {
		// One error is enough for a name.
		if !slices.ContainsFunc(vErrs[:named], func(e *ValidationErr) bool { return e.Field == vErr.Field }) {
			vErrs = append(vErrs, vErr)
		}
	}

	return vErrs
}

func namespaceNameErrs(flatConf *Conf) []*ValidationErr {
	var vErrs []*ValidationErr

	for _, key := range sortKeys(*flatConf) {
		name, ok := (*flatConf)[key].(string)
		if !ok || !isNamespaceName(key, name) {
			continue
		}

		if problem := namespaceNameProblem(name); problem != "" {
			vErr := unwritableErr(key, problem)
			vErr.ErrType = "namespace_name"
			vErrs = append(vErrs, vErr)
		}
	}

	return vErrs
}

// isNamespaceName returns whether key, which has the value name, is the name of
// a namespace.
func isNamespaceName(key, name string) bool {
	section, ok := strings.CutSuffix(key, sep+string(SectionNameStartChar)+name+string(SectionNameEndChar)+sep+KeyName)
	if !ok {
		return false
	}

	section = section[strings.LastIndex(section, sep)+1:]

	return section == keyNamespace || section == PluralOf(keyNamespace)
}

// namespaceNameProblem returns the first character in the name of a namespace
// that the server accepts, but that causes trouble later. Clients and info
// commands use most of these as separators, and a config file ends the name at a
// space or a '#'.
func namespaceNameProblem(name string) string {
	i := strings.IndexAny(name, ":;|/} #")
	if i < 0 {
		return ""
	}

	char := "a '" + name[i:i+1] + "'"
	if name[i] == ' ' {
		char = "a space"
	}

	if strings.ContainsFunc(name, unicode.IsControl) {
		name = strings.Trim(strconv.Quote(name), `"`)
	}

	return fmt.Sprintf("namespace '%s': the name can't have %s", name, char)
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

				// SplitKey can tell this from the end of the name.
				if isNamespaceName(key, value) && !strings.Contains(value+sep, string(SectionNameEndChar)+sep) {
					problem = nameProblem(strings.ReplaceAll(value, string(SectionNameEndChar), "_"))
				}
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
