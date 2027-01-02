package asconfig

import (
	"strings"

	"github.com/go-logr/logr"
)

// Without Strict, what a cluster may be running with is read, and is valid.
func (s *AsConfigTestSuite) TestChecksAreOptional() {
	const tls = "network {\n\ttls a {\n\t\tcert-file /a\n\t\tkey-file /b\n\t\tprotocols -all +TLSv1.2\n\t}\n"

	ldap := func(setting string) string {
		return goodAsConf + "security {\n\tldap {\n\t\tserver ldap://a:389\n\t\t" + setting + "\n\t}\n}\n"
	}
	replace := func(old, with string) string { return strings.Replace(goodAsConf, old, with, 1) }

	for name, tc := range map[string]struct {
		text, readErr, validErr string // the errors with Strict
	}{
		"a DN with a space":        {ldap("query-user-dn cn=read only,dc=a"), "query-user-dn has more than one value", ""},
		"protocols with a space":   {replace("network {\n", tls), "protocols has more than one value", ""},
		"a namespace with a colon": {replace("namespace test", "namespace a:b"), "", "the name can't have a ':'"},
		"a namespace with a slash": {replace("namespace test", "namespace a/b"), "", "the name can't have a '/'"},
		"a section without an end": {strings.TrimSuffix(goodAsConf, "}\n"), "has no end", ""},
		"text after a bracket":     {replace("}\nnetwork", "} x\nnetwork"), "something follows '}'", ""},
	} {
		s.Run(name, func() {
			conf, err := NewASConfigFromBytes(logr.Discard(), []byte(tc.text), AeroConfig)
			s.Require().NoError(err)

			_, vErrs, err := conf.IsValid(logr.Discard(), "8.1.0")
			s.Require().NoError(err)
			s.Empty(vErrs)

			conf, err = NewASConfigFromBytes(logr.Discard(), []byte(tc.text), AeroConfig, Strict())
			if tc.readErr != "" {
				s.Require().ErrorIs(err, ErrConfigParse)
				s.Require().ErrorContains(err, tc.readErr)

				return
			}

			s.Require().NoError(err)

			valid, vErrs, _ := conf.IsValid(logr.Discard(), "8.1.0")
			s.Equal(tc.validErr == "", valid)

			if tc.validErr != "" {
				s.Require().Len(vErrs, 1)
				s.Contains(vErrs[0].Description, tc.validErr)
			}
		})
	}
}

// The same for a config from a map, such as the spec of a cluster.
func (s *AsConfigTestSuite) TestChecksOfMapAreOptional() {
	data := func() map[string]any {
		data, err := readYAML([]byte(goodYAML), false)
		s.Require().NoError(err)

		data["network"].(map[string]any)["tls"] = []any{map[string]any{
			"name": "a", "cert-file": "/a", "key-file": "/b", "protocols": "TLSv1.2, +TLSv1.1",
		}}

		return data
	}

	conf, err := NewMapAsConfig(logr.Discard(), data())
	s.Require().NoError(err)

	_, vErrs, err := conf.IsValid(logr.Discard(), "8.1.0")
	s.Require().NoError(err)
	s.Empty(vErrs)
	s.Contains(conf.ToConfFile(), "TLSv1.2, +TLSv1.1")

	// A caller can still ask whether a config file can have it.
	s.Require().ErrorIs(conf.CheckConfFile(), errUnwritable)

	conf, err = NewMapAsConfig(logr.Discard(), data(), Strict())
	s.Require().NoError(err)

	_, vErrs, err = conf.IsValid(logr.Discard(), "8.1.0")
	s.Require().ErrorIs(err, ErrConfigSchema)
	s.Require().Len(vErrs, 1)
	s.Contains(vErrs[0].Description, "the value has a space")
}

// Without Strict, a setting with more than one value is left out, and the rest is read.
func (s *AsConfigTestSuite) TestLeavesOutSettings() {
	const text = "security {\n\tldap {\n\t\tquery-base-dn dc=a b\n\t\tserver ldap://a\n\t}\n}\n"

	conf, err := NewASConfigFromBytes(logr.Discard(), []byte(text), AeroConfig)
	s.Require().NoError(err)
	s.Equal(Conf{"security.ldap.server": "ldap://a"}, *conf.GetFlatMap())

	conf, err = NewASConfigFromBytes(logr.Discard(), []byte("a: 1\n---\nb: 2\n"), YAML)
	s.Require().NoError(err)
	s.Len(*conf.GetFlatMap(), 1)
	s.EqualValues(1, (*conf.GetFlatMap())["a"])
}
