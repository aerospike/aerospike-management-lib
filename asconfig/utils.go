// Copyright (C) 2018 Aerospike, Inc.
//
// All rights reserved.
//
// THIS IS UNPUBLISHED PROPRIETARY SOURCE CODE. THE COPYRIGHT NOTICE ABOVE DOES
// NOT EVIDENCE ANY ACTUAL OR INTENDED PUBLICATION.

package asconfig

import (
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/go-logr/logr"

	lib "github.com/aerospike/aerospike-management-lib"
	"github.com/aerospike/aerospike-management-lib/info"
)

type sysproptype string

// types of system properties
const (
	FSPATH  sysproptype = "FSPATH"
	NETADDR sysproptype = "NETADDR"
	DEVICE  sysproptype = "DEVICE"
	NONE    sysproptype = "NONE"
)

var BenchmarkConfigs = []string{
	"enable-benchmarks-batch-sub", "enable-benchmarks-read",
	"enable-benchmarks-udf", "enable-benchmarks-write",
	"enable-benchmarks-udf-sub", "enable-benchmarks-storage",
	"enable-benchmarks-fabric", "enable-benchmarks-ops-sub",
	"enable-benchmarks-migrate", "enable-benchmarks-repl",
	"enable-benchmarks-wire-compression",
}

var portRegex = regexp.MustCompile("port")

type humanize func(string) (any, error)

func deHumanizeTime(val string) (any, error) {
	if val == "" {
		return uint64(0), nil
	}

	// Negative values (e.g. set default-ttl -1) take no unit suffix; the schema checks the range.
	if val[0] == '-' {
		return strconv.ParseInt(val, 10, 64)
	}

	endswith := val[len(val)-1]

	var multiplier uint64

	switch endswith {
	case 's', 'S':
		multiplier = 1

	case 'm', 'M':
		multiplier = 60

	case 'h', 'H':
		multiplier = 60 * 60

	case 'd', 'D':
		multiplier = 24 * 60 * 60

	default:
		return strconv.ParseUint(val, 10, 64)
	}

	n, err := strconv.ParseUint(val[:len(val)-1], 10, 64)
	if err != nil {
		return n, err
	}

	if n > math.MaxUint64/multiplier {
		return 0, strconv.ErrRange
	}

	n *= multiplier

	return n, nil
}

func deHumanizeSize(val string) (uint64, error) {
	if val == "" {
		return 0, nil
	}

	endswith := val[len(val)-1]

	var multiplier uint64

	switch endswith {
	case 'K', 'k':
		multiplier = 1024

	case 'M', 'm':
		multiplier = 1024 * 1024

	case 'G', 'g':
		multiplier = 1024 * 1024 * 1024

	case 'T', 't':
		multiplier = 1024 * 1024 * 1024 * 1024

	case 'P', 'p':
		multiplier = 1024 * 1024 * 1024 * 1024 * 1024

	default:
		return strconv.ParseUint(val, 10, 64)
	}

	n, err := strconv.ParseUint(val[:len(val)-1], 10, 64)
	if err != nil {
		return n, err
	}

	if n > math.MaxUint64/multiplier {
		return 0, strconv.ErrRange
	}

	n *= multiplier

	return n, nil
}

// expandConf expands map with flat keys (with sep) to Conf
func expandConf(log logr.Logger, input *Conf, sep string) Conf { //nolint:unparam // We should think about removing the arg 'sep'
	m := expandConfMap(log, input, sep)
	return expandConfList(log, m)
}

// expandConfMap expands flat map to Conf by using sep
// it does not check for list sections
func expandConfMap(log logr.Logger, input *Conf, sep string) Conf {
	m := make(Conf)

	// generate.go adds "security": Conf{} to flatMap to ensure that an empty
	// security context is present in the config. This is required to enable
	// security in server >= 5.7. Sorting the keys ensures "security" is process
	// before "security.*" keys.
	keys := sortKeys(*input)

	for _, k := range keys {
		v := (*input)[k]

		// flattenConf keeps an empty section as a Conf, under its flat key.
		if section, ok := v.(Conf); ok {
			v = expandConfMap(log, &section, sep)
		}

		expandKey(log, m, SplitKey(log, k, sep), v)
	}

	return m
}

// expandConfList expands expected list sections to list of Conf
func expandConfList(log logr.Logger, input Conf) Conf {
	for k, val := range input {
		v, ok := val.(Conf)
		if ok {
			if isListSection(k) || isSpecialListSection(k) {
				// expected list section
				confList := make([]Conf, len(v))
				found := false

				for k2, v2 := range v {
					v2Conf, ok := v2.(Conf)
					if !ok {
						log.V(-1).Info(
							"Wrong value type for list section",
							"section", k, "key", k2, "key", reflect.TypeOf(v2),
						)

						continue
					}

					// fetch index stored by flattenConf
					index, ok := v2Conf[keyIndex].(int)
					if !ok {
						log.V(-1).Info("Index not available", "section", k, "key", k2)

						continue
					}

					if index < 0 || index >= len(confList) {
						log.Error(errDuplicateIndex, "Left out an item of a list section", "section", k, "key", k2)

						continue
					}

					confList[index] = expandConfList(log, v2Conf)

					// index is flattenConf generated field, delete it
					delete(confList[index], keyIndex)

					found = true
				}

				if found {
					input[k] = confList
				}
			} else {
				input[k] = expandConfList(log, v)
			}
		}
	}

	return input
}

func replaceUnderscore(conf Conf) Conf {
	if len(conf) == 0 {
		return conf
	}

	updatedConf := make(Conf, len(conf))

	for k, v := range conf {
		newK := strings.ReplaceAll(k, "_", "-")

		val, ok := v.(Conf)
		if ok {
			updatedConf[newK] = replaceUnderscore(val)
		} else {
			updatedConf[newK] = v
		}
	}

	return updatedConf
}

var namedContextRe = regexp.MustCompile("(namespace|set|dc|tls|datacenter)(=)([^{^}/]*)")
var loggingContextRe = regexp.MustCompile("(logging)(=)([^{^}]*)")

func toAsConfigContext(context string) string {
	// Internal asConfig representation has {} parenthesis
	// around names in named contexts. And has . in it.
	if loggingContextRe.MatchString(context) {
		// logging filename can have / - avoid further replacements
		asConfigCtx := loggingContextRe.ReplaceAllString(
			context,
			fmt.Sprintf("$1.%c$3%c", SectionNameStartChar, SectionNameEndChar),
		)

		return asConfigCtx
	}

	asConfigCtx := namedContextRe.ReplaceAllString(
		context,
		fmt.Sprintf("$1.%c$3%c", SectionNameStartChar, SectionNameEndChar),
	)
	asConfigCtx = strings.ReplaceAll(asConfigCtx, "/", sep)

	return asConfigCtx
}

// toAsConfigKey Returns key which can be used by Config key.
func toAsConfigKey(context, name string) string {
	// Internal asConfig keys have dots
	return fmt.Sprintf("%s%s%s", toAsConfigContext(context), sep, name)
}

// getRawName trims parenthesis and return raw value of
// named context
func getRawName(name string) string {
	return strings.Trim(
		name, fmt.Sprintf("%c%c", SectionNameStartChar, SectionNameEndChar),
	)
}

// getContainedName returns config name and true if key is part of the passed in
// context, otherwise empty string and false
func getContainedName(log logr.Logger, fullKey, context string) (
	string, bool,
) {
	ctx := toAsConfigContext(context)

	if strings.Contains(fullKey, ctx) {
		fKs := SplitKey(log, fullKey, sep)
		cKs := SplitKey(log, ctx, sep)

		// Number of keys in fullKey should
		// be 1 more that ctx
		if len(cKs)+1 != len(fKs) {
			return "", false
		}

		return fKs[len(fKs)-1], true
	}

	return "", false
}

// SplitKey splits key by using sep
// it ignores sep inside sectionNameStartChar and sectionNameEndChar.
// A name can have a sectionNameEndChar in it, other than right before sep.
func SplitKey(log logr.Logger, key, sep string) []string {
	sepRunes := []rune(sep)
	if len(sepRunes) > 1 {
		log.Info("Split expects single char as separator")
		return nil
	}

	openBracket := 0
	inName := false // the part starts with sectionNameStartChar

	var prev rune // 0 at the start of a part

	f := func(c rune) bool {
		if c == sepRunes[0] && openBracket <= 0 && (!inName || prev == SectionNameEndChar) {
			openBracket, inName, prev = 0, false, 0
			return true
		}

		if prev == 0 {
			inName = c == SectionNameStartChar
		}

		prev = c

		switch c {
		case SectionNameStartChar:
			openBracket++
		case SectionNameEndChar:
			openBracket--
		}

		return false
	}

	return strings.FieldsFunc(key, f)
}

func expandKey(log logr.Logger, input Conf, keys []string, val interface{}) {
	if len(keys) == 0 {
		log.Info("expandKey called with empty keys, skipping")

		return
	}

	m := input

	// Traverse all segments except the last, creating intermediate Conf
	// nodes as needed, then assign the value at the final segment.
	// For a single-segment key, assign the value directly.
	for _, k := range keys[:len(keys)-1] {
		m = processKey(log, k, keys, m)
	}

	m[keys[len(keys)-1]] = val
}

func processKey(log logr.Logger, k string, keys []string, m Conf) Conf {
	defer func() {
		if r := recover(); r != nil {
			log.Info("Recovered", "key", k, "keys", keys, "err", r)
		}
	}()

	if v, ok := m[k]; ok {
		m = v.(Conf)
	} else {
		m[k] = make(Conf)
		m = m[k].(Conf)
	}

	return m
}

// flattenConfList flatten list and save index for expandConf
func flattenConfList(log logr.Logger, input []Conf, sectionName, sep string) (Conf, error) {
	res := make(Conf, len(input))
	keyIdx := 0

	for _, v := range input {
		if len(v) == 0 {
			continue
		}

		name, ok := v[KeyName].(string)
		if !ok {
			// Some lists like for storage-engine, index-type, and sindex-type use "type" instead
			// of "name" in order to be compatible with the schema files.
			name, ok = v[keyType].(string)
			if !ok {
				log.V(-1).Info(
					"FlattenConfList not possible for ListSection" +
						" without name or type",
				)

				continue
			}
		}

		// create key for this item as {name}
		// while expanding we are ignoring sep inside {...}
		// still its not complete solution, it fails if user has section names with imbalance parenthesis
		// for ex. namespace name -> test}.abcd
		// but this solution will work for most of the cases and reduce most of the failure scenarios
		name = string(SectionNameStartChar) + name + string(SectionNameEndChar)

		if _, exists := res[name+sep+keyIndex]; exists {
			return nil, fmt.Errorf("duplicate name %q in %s list section", getRawName(name), sectionName)
		}

		flatV, err := flattenConf(log, v, sep)
		if err != nil {
			return nil, err
		}

		for k2, v2 := range flatV {
			res[name+sep+k2] = v2
		}
		// store index for expanding in correct order
		res[name+sep+keyIndex] = keyIdx
		keyIdx++
	}

	return res, nil
}

// flattenConf flatten Conf by creating new key by using sep
func flattenConf(log logr.Logger, input Conf, sep string) (Conf, error) {
	res := make(Conf, len(input))

	for k, v := range input {
		switch v := v.(type) {
		case Conf:
			if len(v) == 0 {
				res[k] = v
			} else {
				flatV, err := flattenConf(log, v, sep)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", k, err)
				}

				for k2, v2 := range flatV {
					res[k+sep+k2] = v2
				}
			}

		case []Conf:
			flatV, err := flattenConfList(log, v, k, sep)
			if err != nil {
				return nil, err
			}

			for k2, v2 := range flatV {
				res[k+sep+k2] = v2
			}

		default:
			res[k] = v
		}
	}

	return res, nil
}

func BaseKey(k string) (baseKey string) {
	s := strings.Split(k, sep)
	return s[len(s)-1]
}

func ContextKey(k string) string {
	contextKey := k

	s := strings.Split(k, sep)
	if len(s) > 1 {
		// Extract the prefix (before the first dot)
		contextKey = s[0]
	}

	return contextKey
}

var nsRe = regexp.MustCompile(`namespace\.({[^.]+})\.(.+)`)
var setRe = regexp.MustCompile(`namespace\.({[^.]+})\.set\.({[^.]+})\.([^.]+)`)
var tlsRe = regexp.MustCompile(`network\.tls\.([^.]+)\.(.+)`)
var logRe = regexp.MustCompile(`logging\.({.+})\.(.+)`)

func changeKey(key string) string {
	if setRe.MatchString(key) {
		key = setRe.ReplaceAllString(key, "namespace._.set._.${3}")
	} else {
		key = nsRe.ReplaceAllString(key, "namespace._.${2}")
	}

	key = tlsRe.ReplaceAllString(key, "network.tls._.${2}")
	key = logRe.ReplaceAllString(key, "logging._.${2}")

	return key
}

// getSystemProperty return property type and their stringified
// values
func getSystemProperty(log logr.Logger, c Conf, key string) (
	stype sysproptype, value []string,
) {
	baseKey := BaseKey(key)
	baseKey = SingularOf(baseKey)
	value = make([]string, 0)

	// Catch all exception for type cast.
	defer func() {
		if r := recover(); r != nil {
			log.V(1).Info(
				"Unexpected type", "type", reflect.TypeOf(c[key]),
				"key", baseKey,
			)

			stype = NONE
		}
	}()

	switch baseKey {
	// device <deviceName>:<shadowDeviceName>
	case keyDevice:
		for _, d := range c[key].([]interface{}) {
			value = append(value, strings.Split(d.(string), colon)...)
		}

		return DEVICE, value

	// file <filename>
	// feature-key-file <filename>
	// work-directory <direname>
	// FIXME FIXME add logging file ...
	case keyFile, keyFeatureKeyFile, "work-directory", "system-path", "user-path",
		"index-checkpoint-path":
		v := c[key]
		switch v := v.(type) {
		case string:
			value = append(value, v)
			return FSPATH, value

		case []interface{}:
			for _, f := range v {
				value = append(value, f.(string))
			}

			return FSPATH, value

		case []string:
			value = append(value, v...)
			return FSPATH, value
		}

		return NONE, value

	case keyAddress, keyTLSAddress, keyAccessAddress,
		keyTLSAccessAddress, keyAlternateAccessAddress,
		keyTLSAlternateAccessAddress:
		v := c[key]
		switch v := v.(type) {
		case []interface{}:
			for _, f := range v {
				value = append(value, f.(string))
			}

			return NETADDR, value

		case []string:
			value = append(value, v...)
			return NETADDR, value
		}

		return NONE, value

	default:
		return NONE, value
	}
}

// isListField return true if passed in key representing
// aerospike config is of type List that is can have multiple
// entries for same config key. The separator is the secondary delimiter
// used in the .yml config and in the response returned from the server.
// As opposed to the aerospike.conf file which uses space delimiters.
// Example of different formats:
//
//	 server response:
//			node-address-port=1.1.1.1:3000;2.2.2.2:3000
//	 yaml config:
//			node-address-ports:
//				- 1.1.1.1:3000
//				- 2.2.2.2:3000
//	 aerospike.conf:
//			node-address-port 1.1.1.1 3000
//			node-address-port 2.2.2.2 3000
func isListField(key string) (exists bool, separator string) {
	bKey := BaseKey(key)
	bKey = SingularOf(bKey)

	switch bKey {
	// TODO: Device with shadow device is not reported by server
	// yet in runtime making it colon separated for now.
	case keyMeshSeedAddressPort, keyTLSMeshSeedAddressPort,
		keyDevice, keyReportDataOp, "node-address-port", keyFeatureKeyFile:
		return true, colon

	case keyFile, keyAddress, keyTLSAddress, keyAccessAddress, "mount",
		keyTLSAccessAddress, keyAlternateAccessAddress, keyTLSAlternateAccessAddress,
		"role-query-pattern", "multicast-group", keyTLSAuthenticateClient,
		keyReportDataOpUser, keyReportDataOpRole:
		return true, ""

	default:
		// TODO: This should use the configuration schema instead.
		// If this field is in singularToPlural or pluralToSingular it is a list field.
		if _, ok := singularToPlural[bKey]; ok && !strings.HasPrefix(key, "logging.") {
			return true, ""
		}

		return false, ""
	}
}

// isIncompleteSetSectionFields returns true if passed in key
// representing aerospike set config which is incomplete and needs
// 'set-' prefix
func isIncompleteSetSectionFields(key string) bool {
	key = BaseKey(key)
	switch key {
	case "disable-eviction", "stop-writes-count":
		return true

	default:
		return false
	}
}

func isInternalField(key string) bool {
	key = BaseKey(key)
	switch key {
	case keyIndex, KeyName:
		return true

	default:
		return false
	}
}

func isListSection(section string) bool {
	section = BaseKey(section)
	section = SingularOf(section)

	switch section {
	case keyNamespace, "dc", keySet, keyTLS, keyFile:
		return true

	default:
		return false
	}
}

// section without name but should consider as list
// for ex. logging
func isSpecialListSection(section string) bool {
	section = BaseKey(section)
	section = SingularOf(section)

	switch section {
	case info.ConfigLoggingContext:
		return true

	default:
		return false
	}
}

// isFormField return true if the field in aerospike Conf is
// not aerospike config value but is present in Conf file by
// virtue of it generated from the config form. Forms are the
// JSON schema for nice form layout in UI.
func isFormField(key string) bool {
	key = BaseKey(key)
	// "name" is id for named sections
	// "storage-engine-type" is type of storage engine.
	switch key {
	case KeyName, "storage-engine-type":
		return true

	default:
		return false
	}
}

// isEmptyField return true if value is either NULL or "". Also,
// for the cases where port number is 0
func isEmptyField(key, value string) bool {
	// "name" is id for named sections
	// "storage-engine-type" is type of storage engine.
	switch {
	case strings.EqualFold(value, "NULL"), strings.EqualFold(value, ""):
		return true

	case portRegex.MatchString(key):
		if value == "0" {
			return true
		}

	default:
		return false
	}

	return false
}

// isSpecialOrNormalBoolField returns true if the passed key
// in aerospike config is boolean type field which can have
// a true/false value in the config or, its mere presence
// indicates a true/false value
// e.g. run-as-daemon fields
func isSpecialOrNormalBoolField(key string) bool {
	return key == "run-as-daemon"
}

// isSpecialBoolField returns true if the passed key
// in aerospike config is boolean type field but does not
// need true or false in config file. Their mere presence
// config file is true/false.
// e.g. namespace and storage level benchmark fields
func isSpecialBoolField(key string) bool {
	return lib.ContainsString(BenchmarkConfigs, key)
}

// isSpecialStringField returns true if the passed key
// in aerospike config is string type field but can have
// bool value also
// e.g. tls-authenticate-client
func isSpecialStringField(key string) bool {
	key = BaseKey(key)
	switch key {
	case keyTLSAuthenticateClient:
		return true

	default:
		return false
	}
}

// isNodeSpecificField returns true if the passed key
// in aerospike config is Node specific field.
func isNodeSpecificField(key string) bool {
	key = SingularOf(key)
	switch key {
	case keyFile, keyDevice, "pidfile",
		keyNodeID, keyAddress, "port", keyAccessAddress, "access-port",
		keyAlternateAccessAddress, keyTLSAddress, "tls-port", keyTLSAccessAddress,
		"tls-access-port", keyTLSAlternateAccessAddress, "tls-alternate-access-port",
		"alternate-access-port", keyMeshSeedAddressPort, keyTLSMeshSeedAddressPort:
		return true
	}

	return false
}

// isNodeSpecificContext returns true if the passed key
// in aerospike config is from Node specific context like logging.
func isNodeSpecificContext(key string) bool {
	if key == "" || strings.Contains(key, "logging.") {
		return true
	}

	return false
}

func isSizeOrTime(key string) (bool, humanize) {
	switch key {
	case "default-ttl", "tomb-raider-eligible-age",
		"tomb-raider-period", "nsup-period", "migrate-fill-delay",
		"tls-refresh-period", "ship-versions-interval", "mrt-duration":
		return true, deHumanizeTime

	case "memory-size", "filesize", "write-block-size",
		"partition-tree-sprigs", "max-write-cache",
		"mounts-size-limit", "index-stage-size",
		"stop-writes-count", "stop-writes-size",
		"mounts-budget", "data-size",
		"quarantine-allocations", "flush-size",
		"post-write-cache", "indexes-memory-budget",
		"sindex-stage-size", "max-record-size",
		"order-by-memory-limit":
		return true, func(v string) (any, error) { return deHumanizeSize(v) }

	default:
		return false, nil
	}
}

func isStorageEngineKey(key string) bool {
	if key == keyStorageEngine || strings.Contains(key, keyStorageEngine+".") {
		return true
	}

	return false
}

func isTypedSection(key string) bool {
	baseKey := BaseKey(key)
	baseKey = SingularOf(baseKey)

	// TODO: This should be derived from the configuration schema
	switch baseKey {
	case keyStorageEngine, "index-type", "sindex-type":
		return true
	default:
		return false
	}
}

func addStorageEngineConfig(
	log logr.Logger, key string, v interface{}, conf Conf,
) {
	if !isStorageEngineKey(key) {
		return
	}

	storageKey := keyStorageEngine

	switch v := v.(type) {
	case map[string]interface{}:
		conf[storageKey] = toConf(log, v)

	case lib.Stats:
		conf[storageKey] = toConf(log, v)

	default:
		vStr, ok := v.(string)
		if key == storageKey {
			if !ok {
				log.V(1).Info(
					"Wrong value type",
					"key", key, "valueType", reflect.TypeOf(v),
				)

				return
			}

			if vStr == "memory" {
				// in-memory storage-engine
				conf[storageKey] = v
			}

			return
		}

		seConf, ok := conf[storageKey].(Conf)
		if !ok {
			conf[storageKey] = make(Conf)
			seConf = conf[storageKey].(Conf)
		}

		key = strings.TrimPrefix(key, keyStorageEngine+".")

		seConf[key] = v
	}
}

// isDelimitedStringField returns true for configuration fields that
// are delimited strings, but not members of a list section. The separator
// represents the delimiter used in the .yml config as opposed to the
// aerospike.conf file which normally uses spaces.
// EX: secrets-address-port: 127.0.0.1:3000
func isDelimitedStringField(key string) (exists bool, separator string) {
	if key == "secrets-address-port" {
		return true, colon
	}

	return false, ""
}

// toConf does deep conversion of map[string]interface{}
// into Conf objects. Also converts the list form in conf
// into map form, if required. This is needed when converting a unmarshalled
// yaml file into Conf object.
func toConf(log logr.Logger, input map[string]interface{}) Conf {
	result := make(Conf)

	if len(input) == 0 {
		return result
	}

	for k, v := range input {
		if isStorageEngineKey(k) {
			addStorageEngineConfig(log, k, v, result)
			continue
		}

		handleValueType(log, k, v, result)

		// Handle logging configuration as a special case.
		// In the general Aerospike configuration, fields like "namespace" and "tls" are typically lists.
		// However, in the logging section, these same fields are represented as strings instead.
		if k == info.ConfigLoggingContext {
			handleLoggingConfig(log, result)
		}
	}

	return result
}

func handleValueType(log logr.Logger, key string, value interface{}, result Conf) {
	switch v := value.(type) {
	case lib.Stats:
		result[key] = toConf(log, v)

	case map[string]interface{}:
		result[key] = toConf(log, v)

	case []map[string]interface{}:
		result[key] = convertMapSlice(log, v)

	case []interface{}:
		result[key] = convertInterfaceSlice(log, key, v)

	case string:
		result[key] = convertString(key, v)

	case bool:
		result[key] = convertBool(key, v)

	case int64:
		if v < 0 {
			result[key] = v
		} else {
			result[key] = uint64(v)
		}

	case uint64:
		result[key] = v

	case float64:
		// security.syslog.local can be -1
		if v < 0 {
			result[key] = int64(v)
		} else {
			result[key] = uint64(v)
		}

	default:
		result[key] = value
	}
}

func handleLoggingConfig(log logr.Logger, result Conf) {
	loggings, ok := result[info.ConfigLoggingContext].([]Conf)
	if !ok {
		log.V(1).Info(
			"logging config is not of expected type []Conf",
			"logging", result[info.ConfigLoggingContext],
		)

		return
	}

	for i := range loggings {
		for k, v := range loggings[i] {
			// Adjust the result for logging configuration by converting list-type fields to string-type,
			// since logging expects fields like "namespace" and "tls" as strings instead of lists.
			switch val := v.(type) {
			case []string:
				if len(val) > 0 {
					loggings[i][k] = val[0]
				}
			case string:
				// If the value is a string, we keep it as is.
			default:
				log.V(1).Info(
					"Unexpected value",
					"type", reflect.TypeOf(v), "key", k, "value", v,
				)
			}
		}
	}

	result[info.ConfigLoggingContext] = loggings
}

// Add other helper functions here...

func convertMapSlice(log logr.Logger, v []map[string]interface{}) (result []Conf) {
	if len(v) == 0 {
		result = make([]Conf, 0)
	} else {
		temp := make([]Conf, len(v))
		for i, m := range v {
			temp[i] = toConf(log, m)
		}

		result = temp
	}

	return result
}

func convertInterfaceSlice(log logr.Logger, k string, v []interface{}) (result interface{}) {
	if len(v) == 0 {
		if isListSection(k) || isSpecialListSection(k) {
			result = make([]Conf, 0)
		} else if ok, _ := isListField(k); ok {
			result = make([]string, 0)
		} else {
			log.V(1).Info(
				"[]interface neither list field or list section",
				"key", k,
			)
		}
	} else {
		v1 := v[0]
		switch v1.(type) {
		case string:
			temp := make([]string, len(v))

			for i, s := range v {
				if str, isStr := s.(string); isStr {
					temp[i] = str
				} else {
					temp[i] = fmt.Sprint(s)
				}
			}

			result = temp

		case map[string]interface{}, lib.Stats:
			temp := make([]Conf, len(v))

			for i, m := range v {
				m1, ok := m.(map[string]interface{})
				if !ok {
					m1, ok = m.(lib.Stats)
				}

				if ok {
					temp[i] = toConf(log, m1)
				} else {
					log.V(1).Info("[]Conf does not have map[string]interface{}")
					break
				}
			}

			result = temp

		default:
			log.V(1).Info(
				"Unexpected value",
				"type", reflect.TypeOf(v), "key", k, "value", v,
			)
		}
	}

	return result
}

func convertString(k, v string) (result interface{}) {
	if ok, _ := isListField(k); ok && k != keyFeatureKeyFile {
		if k == keyTLSAuthenticateClient && (v == "any" || v == "false") {
			result = v
		} else {
			result = []string{v}
		}
	} else {
		result = v
	}

	return result
}

func convertBool(k string, v bool) (result interface{}) {
	if isSpecialStringField(k) {
		if ok, _ := isListField(k); ok {
			if k == keyTLSAuthenticateClient && !v {
				result = strconv.FormatBool(v)
			} else {
				result = []string{strconv.FormatBool(v)}
			}
		} else {
			result = strconv.FormatBool(v)
		}
	} else {
		result = v
	}

	return result
}

func getCfgValue(log logr.Logger, diffKeys []string, flatConf Conf) []CfgValue {
	diffValues := make([]CfgValue, 0, len(diffKeys))

	for _, k := range diffKeys {
		context, name := getContextAndName(log, k, "/")

		diffValues = append(
			diffValues, CfgValue{
				Context: context,
				Name:    name,
				Value:   flatConf[k],
			},
		)
	}

	return diffValues
}

func getContextAndName(log logr.Logger, key, _ string) (context, name string) {
	keys := SplitKey(log, key, sep)
	if len(keys) == 1 {
		return "", ""
	}

	ctx := ""

	for i := 0; i < len(keys)-1; i++ {
		if isListSection(keys[i]) || isSpecialListSection(keys[i]) {
			ctx = fmt.Sprintf("%s/%s=%s", ctx, keys[i], getRawName(keys[i+1]))
			i++
		} else {
			ctx = fmt.Sprintf("%s/%s", ctx, keys[i])
		}
	}

	return strings.Trim(ctx, "/"), keys[len(keys)-1]
}

func GetFlatKey(tokens []string) string {
	var key string

	for _, token := range tokens {
		if ReCurlyBraces.MatchString(token) {
			key += "_."
		} else {
			key = key + token + "."
		}
	}

	return strings.TrimSuffix(key, ".")
}

/*
ToPlural converts the keys that the management lib asconf parser
parses as singular, to the plural keys that the yaml schemas expect
Ex configMap
	configMap{
		"namespace": []configMap{
			...
		}
	}
->
	configMap{
		"namespaces": []configMap{
			...
		}
	}
*/

func ToPlural(k string, v any, m Conf) error {
	// convert asconfig fields/contexts that need to be plural
	// in order to create valid asconfig yaml.
	if plural := PluralOf(k); plural != k {
		// if the config item can be plural or singular and is not a slice
		// then the item should not be converted to the plural form.
		// If the management lib ever parses list entries as anything other
		// than []string this might have to change.
		if isListOrString(k) {
			if _, ok := v.([]string); !ok {
				return nil
			}

			if len(v.([]string)) == 1 {
				// the management lib parses all config fields
				// that are in singularToPlural as lists. If these
				// fields are actually scalars then overwrite the list
				// with the single value
				m[k] = v.([]string)[0]
				return nil
			}
		}

		delete(m, k)
		m[plural] = v
	} else if SingularOf(k) != k {
		// if the plural is the same as the original
		// plural config in input is not allowed
		return fmt.Errorf("%s is not a valid config key", k)
	}

	return nil
}

// isListOrString returns true for special config fields that may be a
// single string value or a list with multiple strings in the schema files
// NOTE: any time the schema changes to make a value
// a string or a list (array) that value needs to be added here
func isListOrString(name string) bool {
	switch name {
	case keyFeatureKeyFile, keyTLSAuthenticateClient:
		return true
	default:
		return false
	}
}

var ReCurlyBraces = regexp.MustCompile(`^\{.*\}$`)

// DynamicConfigMap is a map of config flatten keys and their operations and values
// for eg: "xdr.dcs.{DC3}.node-address-ports": {Remove: []string{"1.1.2.1 3000"}}
type DynamicConfigMap map[string]map[OpType]interface{}

// Based on the Aerospike build version, this function returns the correct namespace set-config command
func namespaceSetConfigCmd(build string) string {
	if build == "" {
		return cmdSetConfigNamespaceID
	}

	if cmp, err := lib.CompareVersions(build, info.CmdNamespaceVersionPivot); err == nil && cmp >= 0 {
		return cmdSetConfigNamespaceNS
	}

	return cmdSetConfigNamespaceID
}
