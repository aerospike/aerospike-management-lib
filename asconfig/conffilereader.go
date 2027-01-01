// Copyright (C) 2018 Aerospike, Inc.
//
// All rights reserved.
//
// THIS IS UNPUBLISHED PROPRIETARY SOURCE CODE. THE COPYRIGHT NOTICE ABOVE DOES
// NOT EVIDENCE ANY ACTUAL OR INTENDED PUBLICATION.

package asconfig

import (
	"bufio"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/go-logr/logr"

	"github.com/aerospike/aerospike-management-lib/utils"
)

var leadcloseWhtspRegex = regexp.MustCompile(`^[\s\p{Zs}]+|[\s\p{Zs}]+$`)
var insideWhtspRegex = regexp.MustCompile(`[\s\p{Zs}]{2,}`)

func parseLine(line string) string {
	input := strings.Split(line, "#")[0]
	final := leadcloseWhtspRegex.ReplaceAllString(input, "")

	final = insideWhtspRegex.ReplaceAllString(final, " ")
	if final == "" || final == " " {
		return ""
	}

	return final
}

func toList(conf Conf) []Conf {
	if len(conf) == 0 {
		return nil
	}

	confList := make([]Conf, 0)

	for k := range conf {
		v := conf[k]
		switch v := v.(type) {
		case Conf:
			v[KeyName] = k
			confList = append(confList, v)

		case []Conf:
			confList = append(confList, v...)

		default:
			continue
		}
	}

	return confList
}

const (
	// maxLineLength is more than a line of a config file needs.
	maxLineLength = 1024 * 1024
	// maxDepth is more than the sections of a config file are nested.
	maxDepth = 16
)

// confParser reads a config file. An error has the number of the line and not what is in
// it. If strict, whatever it can't read is an error. Otherwise, it leaves out much of that.
type confParser struct {
	scanner *bufio.Scanner
	log     logr.Logger
	line    int
	depth   int
	strict  bool
}

func (p *confParser) errorf(format string, args ...any) error {
	return fmt.Errorf("%w: line %d: "+format, append([]any{ErrConfigParse, p.line}, args...)...)
}

func (p *confParser) processSection(tok []string, conf Conf) error {
	cfgName := tok[0]
	// Unnamed Sections are simply processed as Map except special sections like logging
	if len(tok) == 2 {
		if _, ok := conf[cfgName]; !ok {
			conf[cfgName] = make(Conf)
		}

		section, ok := conf[cfgName].(Conf)
		if !ok {
			return p.errorf("%s is given more than once, and not only as a section", cfgName)
		}

		sec, err := p.process(section)
		if err != nil {
			return err
		}

		if isSpecialListSection(cfgName) {
			conf[cfgName] = toList(sec)
		} else {
			conf[cfgName] = sec
		}

		return nil
	}

	// All section starts with > 2 token are named
	// section with possible multiple entries.
	tempConf := make(Conf)
	if err := p.processSection(tok[1:], tempConf); err != nil {
		return err
	}

	if isListSection(cfgName) {
		if _, ok := conf[cfgName]; !ok {
			conf[cfgName] = make([]Conf, 0)
		}

		list, ok := conf[cfgName].([]Conf)
		if !ok {
			return p.errorf("%s is given more than once, and not only as a section", cfgName)
		}

		conf[cfgName] = append(list, toList(tempConf)...)
	} else {
		// Only the sections handled above can be there more than once. The last one counts.
		if _, ok := conf[cfgName]; ok && p.strict {
			return p.errorf("%s is given more than once", cfgName)
		}

		// process a non list named section (typed section)
		seList := toList(tempConf)

		if len(seList) == 0 {
			return nil
		}

		// storage engine device or index-type flash
		if isTypedSection(cfgName) {
			// storage engine is a named section, but it is not list so use first entry.
			// the schema files expect index-type and storage-engine to have a type field, not name, so replace it
			seList[0][keyType] = seList[0][KeyName]
		}

		delete(seList[0], KeyName)
		conf[cfgName] = seList[0]
	}

	return nil
}

// addToStrList returns whether the setting is a list so far.
func addToStrList(conf Conf, cfgName, val string) bool {
	if _, ok := conf[cfgName]; !ok {
		conf[cfgName] = make([]string, 0)
	}

	l, ok := conf[cfgName].([]string)
	if ok {
		conf[cfgName] = append(l, val)
	}

	return ok
}

func (p *confParser) writeConf(tok []string, conf Conf) error {
	cfgName := tok[0]

	// Handle special case for tls-authentication-client which can be a list
	// or a string depending on its value
	if cfgName == keyTLSAuthenticateClient {
		if len(tok) < 2 {
			return p.errorf("tls-authenticate-client requires a value")
		}

		v := strings.ToLower(tok[1])
		if v == "false" || v == "any" {
			if _, ok := conf[cfgName]; ok {
				return p.errorf("tls-authenticate-client must only use 'any', 'false', or one or more subject names")
			}

			conf[cfgName] = tok[1]

			return nil
		}
	}

	// Handle List Field that gets concatenated
	// Ex: node-address-port 10.20.10 tlsname 3000
	if ok, listSep := isListField(cfgName); ok {
		// we never want to concat list entries without a separator while parsing asconfig
		// because we loose the individual entries if we do
		if listSep == "" {
			listSep = " "
		}

		if !addToStrList(conf, cfgName, strings.Join(tok[1:], listSep)) && p.strict {
			return p.errorf("%s is given more than once, and one of its values can't be in a list", cfgName)
		}

		return nil
	}

	// Handle delimiter separated strings
	// Ex: node-address-port 10.20.10 tlsname 3000
	if ok, delim := isDelimitedStringField(cfgName); ok {
		// we never want to concat separated string entries without a separator while parsing asconfig
		// because we loose the individual entries if we do
		if delim == "" {
			delim = " "
		}

		conf[cfgName] = strings.Join(tok[1:], delim)

		return nil
	}

	// Handle human readable content
	if ok, humanizeFn := isSizeOrTime(cfgName); ok {
		if v, err := humanizeFn(tok[1]); err == nil {
			conf[cfgName] = v
		} else {
			conf[cfgName] = tok[1]
		}

		return nil
	}
	// More special Case handling
	switch cfgName {
	case "context":
		if len(tok) < 3 {
			return p.errorf("a logging context requires a context name and a level")
		}

		conf[tok[1]] = tok[2]

	default:
		if len(tok) > 2 {
			err := p.errorf("%s has more than one value", cfgName)
			if p.strict {
				return err
			}

			p.log.Error(err, "Left out a setting", "config", cfgName)

			break
		}

		conf[cfgName] = parseValue(cfgName, tok[1])
	}

	return nil
}

func parseValue(k string, val interface{}) interface{} {
	valStr, ok := val.(string)
	if !ok {
		return val
	}

	if utils.IsStringField(k) {
		return val
	}

	if value, err := strconv.ParseInt(valStr, 10, 64); err == nil {
		return value
	} else if value, err := strconv.ParseUint(valStr, 10, 64); err == nil {
		return value
	} else if value, err := strconv.ParseFloat(valStr, 64); err == nil {
		return value
	} else if value, err := strconv.ParseBool(valStr); err == nil {
		return value
	}

	return valStr
}

func process(log logr.Logger, scanner *bufio.Scanner, conf Conf, strict bool) (Conf, error) {
	scanner.Buffer(nil, maxLineLength)

	conf, err := (&confParser{log: log, scanner: scanner, strict: strict}).process(conf)
	if err != nil {
		log.V(1).Info("Unable to parse the config file", "err", err)
		return nil, err
	}

	return conf, nil
}

// process reads up to the end of a section, or at the top level, of the file.
func (p *confParser) process(conf Conf) (Conf, error) {
	p.depth++
	defer func() { p.depth-- }()

	if p.depth > maxDepth {
		return nil, p.errorf("more than %d nested sections", maxDepth)
	}

	start := p.line

	for p.scanner.Scan() {
		p.line++

		line := parseLine(p.scanner.Text())
		if line == "" {
			continue
		}

		tok := strings.Split(line, " ")

		if p.strict {
			if err := p.checkLine(p.scanner.Text(), tok); err != nil {
				return nil, err
			}
		}

		// End of Section
		if tok[0] == "}" {
			return conf, nil
		}

		if err := p.processLine(tok, conf); err != nil {
			return nil, err
		}
	}

	if err := p.scanner.Err(); err != nil {
		p.line++
		return nil, p.errorf("%w", err)
	}

	if p.depth > 1 && p.strict {
		return nil, p.errorf("the section that starts in line %d has no end", start)
	}

	return conf, nil
}

// checkLine returns an error for a line that isn't read the way it looks. The line
// split into words is tok.
func (p *confParser) checkLine(line string, tok []string) error {
	if err := p.checkNamespaceLine(line); err != nil {
		return err
	}

	lastToken := tok[len(tok)-1]

	switch {
	case tok[0] == "}" && p.depth == 1:
		return p.errorf("'}' without a section that it ends")
	case tok[0] == "}" && len(tok) > 1:
		return p.errorf("something follows '}'")
	case tok[0] == "}":
		return nil
	case lastToken != "{" && slices.Contains(tok, "{"):
		return p.errorf("nothing can follow '{' in a line")
	// These would be taken for a part of the keys that flattenConf makes.
	case strings.ContainsAny(tok[0], ".{}<>") && len(tok) > 1:
		return p.errorf("the name of a setting has a character that isn't allowed")
	default:
		return nil
	}
}

// checkNamespaceLine returns an error if a space or a '#' cuts the name of a
// namespace short. The server ignores what follows them.
func (p *confParser) checkNamespaceLine(line string) error {
	words := strings.Fields(line)
	if len(words) < 2 || words[0] != keyNamespace {
		return nil
	}

	var name []string

	for _, word := range words[1:] {
		// The section starts here, or a comment.
		if word == "{" || strings.HasPrefix(word, "{#") || strings.HasPrefix(word, "#") {
			break
		}

		name = append(name, word)

		if strings.Contains(word, "#") {
			break
		}
	}

	if len(name) > 1 || strings.Contains(strings.Join(name, ""), "#") {
		return p.errorf("%s", namespaceNameProblem(strings.Join(name, " ")))
	}

	return nil
}

func (p *confParser) processLine(tok []string, conf Conf) error {
	lastToken := tok[len(tok)-1]
	if lastToken != "{" && strings.HasSuffix(lastToken, "{") {
		return p.errorf("there must be a space before '{'")
	}

	// Except end of section there should
	// be atleast 2 tokens
	if len(tok) < 2 {
		// if enable benchmark presence is
		// enable
		if isSpecialBoolField(tok[0]) || isSpecialOrNormalBoolField(tok[0]) {
			conf[tok[0]] = true
			return nil
		}

		return p.errorf("a setting without a value")
	}

	// Start section
	if lastToken == "{" {
		return p.processSection(tok, conf)
	}

	return p.writeConf(tok, conf)
}
