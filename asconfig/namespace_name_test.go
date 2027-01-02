package asconfig

import (
	"strings"

	"github.com/go-logr/logr"
	"github.com/go-logr/logr/funcr"
)

const goodAsConf = `
service {
	cluster-name test
}
network {
	service {
		port 3000
	}
	heartbeat {
		mode mesh
		port 3002
	}
	fabric {
		port 3001
	}
}
namespace test {
	replication-factor 2
	storage-engine memory {
		data-size 1G
	}
	set s1 {
		default-ttl 5
	}
}
`

// load returns the config with namespace name in each form.
func (s *AsConfigTestSuite) load(name string) map[string]*AsConfig {
	asConf, err := NewASConfigFromBytes(logr.Discard(),
		[]byte(strings.Replace(goodAsConf, "namespace test {", "namespace "+name+" {", 1)), AeroConfig, Strict())
	s.Require().NoError(err)

	yaml, err := NewASConfigFromBytes(logr.Discard(),
		[]byte(strings.Replace(goodYAML, "- name: test", `- name: "`+name+`"`, 1)), YAML, Strict())
	s.Require().NoError(err)

	return map[string]*AsConfig{"conf": asConf, "yaml": yaml, "map": s.loadMap(name)}
}

func (s *AsConfigTestSuite) loadMap(name string) *AsConfig {
	data, err := readYAML([]byte(goodYAML), true)
	s.Require().NoError(err)

	data["namespaces"].([]any)[0].(map[string]any)["name"] = name

	conf, err := NewMapAsConfig(logr.Discard(), data, Strict())
	s.Require().NoError(err)

	return conf
}

func (s *AsConfigTestSuite) requireNameError(conf *AsConfig, want string) {
	for _, version := range []string{"6.4.0", "7.2.0", "8.2.1"} {
		valid, vErrs, err := conf.IsValid(logr.Discard(), version)
		s.Require().ErrorIs(err, ErrConfigSchema)
		s.False(valid)

		var got []string

		for _, vErr := range vErrs {
			if strings.HasSuffix(vErr.Field, KeyName) {
				got = append(got, vErr.Description)
			}
		}

		s.Equal([]string{want}, got)
	}
}

func (s *AsConfigTestSuite) TestNamespaceNameRefused() {
	for _, char := range []string{":", ";", "|", "/", "}"} {
		for form, conf := range s.load("a" + char + "b") {
			s.Run(form+" "+char, func() {
				s.requireNameError(conf, "namespace 'a"+char+"b': the name can't have a '"+char+"'")

				// It can still be written, for those who skip the validation.
				s.Require().NoError(conf.CheckConfFile())
				s.Contains(conf.ToConfFile(), "namespace a"+char+"b {")
				s.Equal("a"+char+"b", (*conf.ToMap())["namespaces"].([]Conf)[0]["name"])
			})
		}
	}

	for char, want := range map[string]string{" ": "a space", "#": "a '#'"} {
		conf := s.loadMap("a" + char + "b")
		s.requireNameError(conf, "namespace 'a"+char+"b': the name can't have "+want)
		s.Require().ErrorIs(conf.CheckConfFile(), errUnwritable)
	}

	// A name that ends at the wrong place in the keys of flattenConf.
	s.Require().ErrorIs(s.loadMap("a}.b").CheckConfFile(), errUnwritable)
}

func (s *AsConfigTestSuite) TestNamespaceNameInXDR() {
	conf, err := NewASConfigFromBytes(logr.Discard(), []byte(goodAsConf+`
xdr {
	dc dc1 {
		namespace a:b {
		}
	}
}
`), AeroConfig, Strict())
	s.Require().NoError(err)
	s.requireNameError(conf, "namespace 'a:b': the name can't have a ':'")
}

func (s *AsConfigTestSuite) TestNamespaceNameAccepted() {
	for _, name := range []string{"a,b", "a.b", "a@b", "aéb", "a-b", "a_b", "test"} {
		for form, conf := range s.load(name) {
			s.Run(form+" "+name, func() {
				_, vErrs, err := conf.IsValid(logr.Discard(), "8.2.1")
				s.Require().NoError(err)
				s.Empty(vErrs)
				s.Contains(conf.ToConfFile(), "namespace "+name+" {")
			})
		}
	}
}

// The names of anything else aren't checked for these.
func (s *AsConfigTestSuite) TestOtherNames() {
	conf, err := NewASConfigFromBytes(logr.Discard(),
		[]byte(strings.Replace(goodAsConf, "set s1 {", "set namespaces:x {", 1)), AeroConfig, Strict())
	s.Require().NoError(err)

	_, vErrs, err := conf.IsValid(logr.Discard(), "8.2.1")
	s.Require().NoError(err)
	s.Empty(vErrs)
}

func (s *AsConfigTestSuite) TestNamespaceLine() {
	for line, want := range map[string]string{
		"namespace a b {":       "line 17: namespace 'a b': the name can't have a space",
		"namespace\ta\tb {":     "line 17: namespace 'a b': the name can't have a space",
		"namespace a b { # c":   "line 17: namespace 'a b': the name can't have a space",
		"namespace a#b {":       "line 17: namespace 'a#b': the name can't have a '#'",
		"namespace a# {":        "line 17: namespace 'a#': the name can't have a '#'",
		"namespace a b":         "line 17: namespace 'a b': the name can't have a space",
		"namespace a#b":         "line 17: namespace 'a#b': the name can't have a '#'",
		"namespace test {":      "",
		"namespace test { # c":  "",
		"namespace test {# c":   "",
		"namespace test {#c d":  "",
		"  namespace  test  { ": "",
	} {
		s.Run(line, func() {
			_, err := NewASConfigFromBytes(logr.Discard(),
				[]byte(strings.Replace(goodAsConf, "namespace test {", line, 1)), AeroConfig, Strict())
			if want == "" {
				s.Require().NoError(err)
				return
			}

			s.Require().ErrorIs(err, ErrConfigParse)
			s.Require().ErrorContains(err, want)
		})
	}
}

func (s *AsConfigTestSuite) TestSplitKeyNames() {
	for key, want := range map[string][]string{
		"namespaces.{a.b}.name":           {"namespaces", "{a.b}", "name"},
		"namespaces.{a}b}.name":           {"namespaces", "{a}b}", "name"},
		"namespaces.{a}b.c}.name":         {"namespaces", "{a}b.c}", "name"},
		"namespaces.{}}.sets.{s.1}.name":  {"namespaces", "{}}", "sets", "{s.1}", "name"},
		"namespaces.{a.{b}.c}.sets.{s}.x": {"namespaces", "{a.{b}.c}", "sets", "{s}", "x"},
		"namespaces.{a}":                  {"namespaces", "{a}"},
		"service.port":                    {"service", "port"},
	} {
		s.Equal(want, SplitKey(logr.Discard(), key, sep), key)
	}
}

func (s *AsConfigTestSuite) TestGenerateWarnsAboutNamespaceName() {
	for name, warns := range map[string]bool{"a:b": true, "a}b": true, "a.b": false} {
		var logged strings.Builder

		log := funcr.New(func(_, args string) { logged.WriteString(args) }, funcr.Options{})

		s.mockGetter.EXPECT().AllConfigs().Return(Conf{"namespaces": Conf{name: Conf{"replication-factor": 3}}}, nil)
		s.mockGetter.EXPECT().GetAsInfo("metadata").Return(
			Conf{"metadata": Conf{"asd_build": "8.1.0.0", "node_id": "B9"}}, nil)

		conf, err := GenerateConf(log, s.mockGetter, true)
		s.Require().NoError(err)
		s.Equal(name, conf.Conf["namespaces"].([]Conf)[0]["name"])
		s.EqualValues(3, conf.Conf["namespaces"].([]Conf)[0]["replication-factor"])
		s.Equal(warns, strings.Contains(logged.String(), "namespace '"+name+"'"))
	}
}
