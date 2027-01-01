package asconfig

import (
	"strings"

	"github.com/go-logr/logr"

	lib "github.com/aerospike/aerospike-management-lib"
	"github.com/aerospike/aerospike-management-lib/info"
)

const goodYAML = `
service:
  cluster-name: test
network:
  service: {port: 3000}
  heartbeat: {mode: mesh, port: 3002}
  fabric: {port: 3001}
namespaces:
- name: test
  replication-factor: 2
  storage-engine: {type: memory, data-size: 1073741824}
`

func (s *AsConfigTestSuite) TestYAMLErrors() {
	replace := func(old, with string) string { return strings.Replace(goodYAML, old, with, 1) }

	for name, tc := range map[string]struct{ text, want string }{
		"two documents":      {goodYAML + "---\nsecurity: {}\n", "more than one document"},
		"a number as a name": {replace("- name: test", "- name: 2024"), "namespaces[0]: it needs a name"},
		"a misspelled name":  {replace("- name: test", "- Name: test"), "namespaces[0]: it needs a name"},
		"an empty name":      {replace("name: test\n  rep", `name: ""`+"\n  rep"), "namespaces[0]: it needs a name"},
		"a date": {
			replace("cluster-name: test", "cluster-name: 2024-01-01"), "service.cluster-name: put quotes",
		},
		"a fraction": {
			replace("replication-factor: 2", "replication-factor: 2.9"),
			"namespaces[0].replication-factor: not a whole",
		},
		"an internal key": {
			replace("- name: test", "- \"<index>\": 7\n  name: test"), "a character that isn't allowed",
		},
		"a key with a dot":      {goodYAML + "\"network.tls\": {}\n", "a character that isn't allowed"},
		"a number as a setting": {goodYAML + "1: {2: x}\n", ""},
	} {
		s.Run(name, func() {
			_, err := NewASConfigFromBytes(logr.Discard(), []byte(tc.text), YAML, Strict())
			s.Require().Error(err)
			s.Require().ErrorContains(err, tc.want)
		})
	}

	for _, text := range []string{
		goodYAML, "", goodYAML + "security: {}\n", replace("replication-factor: 2", "replication-factor: 2.0"),
	} {
		_, err := NewASConfigFromBytes(logr.Discard(), []byte(text), YAML, Strict())
		s.Require().NoError(err)
	}
}

func (s *AsConfigTestSuite) TestSplitListValue() {
	for value, want := range map[string]string{
		"10.0.0.1:3002":           "10.0.0.1 3002",
		"[2001:db8::1]:3002":      "2001:db8::1 3002",
		"[2001:db8::1]:3000:name": "2001:db8::1 3000 name",
		"":                        "",
	} {
		s.Equal(want, splitListValue("node-address-port", value, ":"))
	}

	s.Equal("secrets:res:key", splitListValue(keyFeatureKeyFile, "secrets:res:key", ":"))
}

func (s *AsConfigTestSuite) TestDeHumanizeTimeOverflow() {
	_, err := deHumanizeTime("213503982334602d")
	s.Require().Error(err)

	value, err := deHumanizeTime("30d")
	s.Require().NoError(err)
	s.Equal(uint64(30*24*60*60), value)
}

// generateFrom runs GenerateConf on a server's reply.
func (s *AsConfigTestSuite) generateFrom(namespace, extra Conf) (Conf, error) {
	configs := Conf{"namespaces": Conf{"test": namespace}, "service": Conf{"cluster-name": "x"}}
	for key, value := range extra {
		configs[key] = value
	}

	s.mockGetter.EXPECT().AllConfigs().Return(configs, nil)
	s.mockGetter.EXPECT().GetAsInfo("metadata").Return(
		Conf{"metadata": Conf{"asd_build": "8.1.0.0", "node_id": "B9"}}, nil)

	conf, err := GenerateConf(logr.Discard(), s.mockGetter, true)
	if err != nil {
		return nil, err
	}

	return conf.Conf, nil
}

// Node B9 isn't in the rack of node AB9.
func (s *AsConfigTestSuite) TestGenerateRackOfNode() {
	for range 20 { // The order of a map is random.
		conf, err := s.generateFrom(Conf{}, Conf{info.ConfigRacksContext: []lib.Stats{
			{"ns": "test", "rack_1": "AB9,B90", "rack_2": "B1,b9", "rack_3": "1B9"},
		}})
		s.Require().NoError(err)
		s.EqualValues(2, conf["namespaces"].([]Conf)[0]["rack-id"])
	}
}

// Only the path tells syslog from a file, whose name can be anything.
func (s *AsConfigTestSuite) TestGenerateLogFiles() {
	level := func() Conf { return Conf{"misc": "INFO"} }

	conf, err := s.generateFrom(Conf{}, Conf{info.ConfigLoggingContext: Conf{
		"stderr": level(), "/dev/log": level(),
		"/var/log/audit": level(), "/var/log/debug.txt": level(), "/var/log/a.log": level(),
	}})
	s.Require().NoError(err)

	s.ElementsMatch(
		[]string{"console", "syslog", "/var/log/audit", "/var/log/debug.txt", "/var/log/a.log"},
		namesOf(conf["logging"].([]Conf)),
	)
}

func namesOf(sections []Conf) []string {
	names := make([]string, len(sections))
	for i, section := range sections {
		names[i], _ = section["name"].(string)
	}

	return names
}
