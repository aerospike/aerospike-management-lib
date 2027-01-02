package asconfig

import (
	"log"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	"github.com/stretchr/testify/suite"
	"go.uber.org/mock/gomock"
)

type AsConfigTestSuite struct {
	suite.Suite
	mockGetter *MockConfGetter
	ctrl       *gomock.Controller
}

func (s *AsConfigTestSuite) SetupSuite() {
	schemaDir := os.Getenv("TEST_SCHEMA_DIR")
	if schemaDir == "" {
		log.Printf("Env var TEST_SCHEMA_DIR must be set.")
		s.T().Fail()
	}

	err := Init(logr.Discard(), schemaDir)
	if err != nil {
		s.T().Fatal(err)
	}
}

func (s *AsConfigTestSuite) SetupTest() {
	s.ctrl = gomock.NewController(s.T())
	s.mockGetter = NewMockConfGetter(s.ctrl)
}

func (s *AsConfigTestSuite) TestAsConfigGetFlatMap() {
	testCases := []struct {
		name        string
		inputMap    map[string]interface{}
		expected    *Conf    // nil for error cases
		errContains []string // non-empty when an error is expected
	}{
		// --- success cases: verify the resulting flat map ---
		{
			name: "namespace context",
			inputMap: map[string]interface{}{
				"namespaces": []map[string]interface{}{
					{
						"name": "test",
						"storage-engine": map[string]interface{}{
							"type": "memory",
						},
					},
					{
						"name": "bar",
						"storage-engine": map[string]interface{}{
							"type": "memory",
						},
					},
				},
			},
			expected: &Conf{
				"namespaces.{test}.<index>":             0,
				"namespaces.{test}.name":                "test",
				"namespaces.{test}.storage-engine.type": "memory",
				"namespaces.{bar}.<index>":              1,
				"namespaces.{bar}.name":                 "bar",
				"namespaces.{bar}.storage-engine.type":  "memory",
			},
		},
		{
			name: "valid config with unique names across all list sections",
			inputMap: map[string]interface{}{
				"namespaces": []map[string]interface{}{
					{"name": "ns1", "replication-factor": 2},
					{"name": "ns2", "replication-factor": 3},
				},
				"network": map[string]interface{}{
					"tls": []map[string]interface{}{
						{"name": "tls-fabric"},
						{"name": "tls-service"},
					},
				},
			},
		},

		// --- error cases: duplicate names in list sections ---
		{
			name: "duplicate namespace names",
			inputMap: map[string]interface{}{
				"namespaces": []map[string]interface{}{
					{"name": "test", "replication-factor": 2},
					{"name": "test", "replication-factor": 3},
				},
			},
			errContains: []string{"test", "namespaces"},
		},
		{
			// namespaces.sets is an array-of-object keyed by "name" in 8.x schema.
			name: "duplicate set names within a namespace",
			inputMap: map[string]interface{}{
				"namespaces": []map[string]interface{}{
					{
						"name": "test",
						"sets": []map[string]interface{}{
							{"name": "setA", "disable-eviction": true},
							{"name": "setA", "disable-eviction": false},
						},
					},
				},
			},
			errContains: []string{"setA", "sets"},
		},
		{
			name: "duplicate TLS names",
			inputMap: map[string]interface{}{
				"network": map[string]interface{}{
					"tls": []map[string]interface{}{
						{"name": "abc", "cert-file": "/etc/certs/cert.pem"},
						{"name": "abc", "cert-file": "/etc/certs/cert2.pem"},
					},
				},
			},
			errContains: []string{"network:", "abc", "tls"},
		},
		{
			name: "duplicate XDR DC names",
			inputMap: map[string]interface{}{
				"xdr": map[string]interface{}{
					"dcs": []map[string]interface{}{
						{"name": "DC1", "node-address-ports": "1.1.1.1 3000"},
						{"name": "DC1", "node-address-ports": "2.2.2.2 3000"},
					},
				},
			},
			errContains: []string{"xdr:", "DC1", "dcs"},
		},
		{
			name: "duplicate logging sink names",
			inputMap: map[string]interface{}{
				"logging": []map[string]interface{}{
					{"name": "/var/log/aerospike/aerospike.log"},
					{"name": "/var/log/aerospike/aerospike.log"},
				},
			},
			errContains: []string{"/var/log/aerospike/aerospike.log", "logging"},
		},
		{
			name: "duplicate namespace names within an XDR DC",
			inputMap: map[string]interface{}{
				"xdr": map[string]interface{}{
					"dcs": []map[string]interface{}{
						{
							"name": "DC1",
							"namespaces": []map[string]interface{}{
								{"name": "ns1", "bin-policy": "all"},
								{"name": "ns1", "bin-policy": "no-bins"},
							},
						},
					},
				},
			},
			errContains: []string{"xdr:", "ns1", "namespaces"},
		},
	}

	for _, tc := range testCases {
		s.Run(tc.name, func() {
			logger := logr.Discard()

			asConfig, err := NewMapAsConfig(logger, tc.inputMap)

			if len(tc.errContains) > 0 {
				s.Assert().Error(err)

				for _, substr := range tc.errContains {
					s.Assert().ErrorContains(err, substr)
				}

				s.Assert().Nil(asConfig)
			} else {
				s.Assert().NoError(err)

				if tc.expected != nil {
					s.Assert().Equal(tc.expected, asConfig.GetFlatMap())
				}
			}
		})
	}
}

func (s *AsConfigTestSuite) TestAsConfigGetDiff() {
	testCases := []struct {
		name       string
		inputConf1 map[string]interface{}
		inputConf2 map[string]interface{}
		expected   DynamicConfigMap
	}{
		{
			"General differences",
			map[string]interface{}{
				"namespaces": []map[string]interface{}{
					{
						"name":               "test",
						"replication-factor": 3,
						"storage-engine": map[string]interface{}{
							"type": "device",
						},
					},
					{
						"name": "bar",
						"storage-engine": map[string]interface{}{
							"type": "memory",
						},
					},
				},
				"xdr": map[string]interface{}{
					"dcs": []map[string]interface{}{
						{
							"name":               "DC1",
							"node-address-ports": "1.1.1.1 3000",
							"namespaces": []map[string]interface{}{
								{
									"name":        "ns1",
									"bin-policy":  "no-bins",
									"ignore-sets": []string{"set1"},
								},
							},
						},
					},
				},
				"security": map[string]interface{}{
					"log": map[string]interface{}{
						"report-data-op": []string{"ns1 set1", "ns3 set2"},
					},
				},
			},
			map[string]interface{}{
				"namespaces": []map[string]interface{}{
					{
						"name": "test",
						"storage-engine": map[string]interface{}{
							"type": "memory",
						},
					},
					{
						"name":               "bar",
						"replication-factor": 3,
						"storage-engine": map[string]interface{}{
							"type": "memory",
						},
					},
				},
				"xdr": map[string]interface{}{
					"dcs": []map[string]interface{}{
						{
							"name":               "DC3",
							"node-address-ports": "1.1.1.1 3000",
							"namespaces": []map[string]interface{}{
								{
									"name":       "ns1",
									"bin-policy": "all",
								},
							},
						},
					},
				},
				"security": map[string]interface{}{
					"log": map[string]interface{}{
						"report-data-op": []string{"ns1 set1", "ns2 set2"},
					},
				},
			},

			DynamicConfigMap{
				"namespaces.{test}.storage-engine.type":     {Update: "device"},
				"xdr.dcs.{DC1}.namespaces.{ns1}.bin-policy": {Update: "no-bins"},
				"security.log.report-data-op": {Add: []string{"ns3 set2"},
					Remove: []string{"ns2 set2"}},
				"xdr.dcs.{DC3}.name":                         {Remove: "DC3"},
				"xdr.dcs.{DC1}.node-address-ports":           {Add: []string{"1.1.1.1 3000"}},
				"xdr.dcs.{DC1}.namespaces.{ns1}.name":        {Add: "ns1"},
				"xdr.dcs.{DC1}.name":                         {Add: "DC1"},
				"xdr.dcs.{DC1}.namespaces.{ns1}.ignore-sets": {Add: []string{"set1"}},
				"namespaces.{test}.replication-factor":       {Update: 3},
				"namespaces.{bar}.replication-factor":        {Update: uint64(2)},
			},
		},
		{
			"Partial Context differences: adding",
			map[string]interface{}{
				"security": map[string]interface{}{
					"log": map[string]interface{}{
						"report-data-op": []string{"ns1 set1", "ns3 set2"},
					},
				},
			},
			map[string]interface{}{
				"security": map[string]interface{}{},
			},

			DynamicConfigMap{
				"security.log.report-data-op": {Add: []string{"ns1 set1", "ns3 set2"}},
			},
		},

		{
			"Partial Context differences: removing",
			map[string]interface{}{
				"security": map[string]interface{}{},
			},
			map[string]interface{}{
				"security": map[string]interface{}{
					"log": map[string]interface{}{
						"report-authentication": true,
						"report-data-op":        []string{"ns1 set1", "ns3 set2"},
					},
				},
			},
			DynamicConfigMap{
				"security.log.report-authentication": {Update: false},
				"security.log.report-data-op":        {Remove: []string{"ns1 set1", "ns3 set2"}},
			},
		},

		{
			"DCS field differences",
			map[string]interface{}{
				"xdr": map[string]interface{}{
					"dcs": []map[string]interface{}{
						{
							"name":               "DC3",
							"node-address-ports": []string{"1.1.1.1 3000"},
							"namespaces": []map[string]interface{}{
								{
									"name":       "ns1",
									"bin-policy": "all",
								},
							},
						},
					},
				},
			},
			map[string]interface{}{
				"xdr": map[string]interface{}{
					"dcs": []map[string]interface{}{
						{
							"name":               "DC3",
							"node-address-ports": []string{"1.1.2.1 3000"},
							"namespaces": []map[string]interface{}{
								{
									"name":       "ns1",
									"bin-policy": "no-bins",
								},
							},
						},
					},
				},
			},
			DynamicConfigMap{
				"xdr.dcs.{DC3}.node-address-ports": {Add: []string{"1.1.1.1 3000"},
					Remove: []string{"1.1.2.1 3000"}},
				"xdr.dcs.{DC3}.namespaces.{ns1}.bin-policy": {Update: "all"},
			},
		},
		{
			"DCS Namespace add/remove field differences",
			map[string]interface{}{
				"xdr": map[string]interface{}{
					"dcs": []map[string]interface{}{
						{
							"name": "DC3",
							"namespaces": []map[string]interface{}{
								{
									"name":       "ns1",
									"bin-policy": "all",
								},
							},
						},
					},
				},
			},
			map[string]interface{}{
				"xdr": map[string]interface{}{
					"dcs": []map[string]interface{}{
						{
							"name": "DC3",
							"namespaces": []map[string]interface{}{
								{
									"name":       "ns2",
									"bin-policy": "all",
								},
							},
						},
					},
				},
			},
			DynamicConfigMap{
				"xdr.dcs.{DC3}.namespaces.{ns1}.name":       {Add: "ns1"},
				"xdr.dcs.{DC3}.namespaces.{ns2}.name":       {Remove: "ns2"},
				"xdr.dcs.{DC3}.namespaces.{ns1}.bin-policy": {Update: "all"},
			},
		},
	}

	for _, tc := range testCases {
		s.Run(tc.name, func() {
			logger := logr.Discard()

			asConfig1, err := NewMapAsConfig(logger, tc.inputConf1)
			s.Assert().Nil(err)
			asConfig2, err := NewMapAsConfig(logger, tc.inputConf2)
			s.Assert().Nil(err)
			diff, err := ConfDiff(logger, *asConfig1.baseConf, *asConfig2.baseConf, false, "7.0.0")

			s.Assert().Nil(err)
			s.Assert().Equal(tc.expected, diff)
		})
	}
}

func (s *AsConfigTestSuite) TestAsConfigIsDynamic() {
	testCases := []struct {
		name      string
		inputConf DynamicConfigMap
		expected  bool
	}{
		{
			"static fields",
			DynamicConfigMap{
				"namespaces.{test}.storage-engine.type":     {Update: "device"},
				"xdr.dcs.{DC1}.namespaces.{ns1}.bin-policy": {Update: "no-bins"},
				"security.log.report-data-op": {Add: []string{"ns3 set2"},
					Remove: []string{"ns2 set2"}},
				"xdr.dcs.{DC3}.name":                  {Remove: "DC3"},
				"xdr.dcs.{DC1}.node-address-ports":    {Update: []string{"1.1.1.1 3000"}},
				"xdr.dcs.{DC1}.namespaces.{ns1}.name": {Add: "ns1"},
				"xdr.dcs.{DC1}.name":                  {Add: "DC1"},
			},

			false,
		},
		{
			"dynamic fields",
			DynamicConfigMap{
				"security.log.report-data-op": {Add: []string{"ns3 set2"},
					Remove: []string{"ns2 set2"}},
				"service.proto-fd-max": {Update: "1000"},
			},

			true,
		},
		{
			"advertise-ipv6 is considered static",
			DynamicConfigMap{
				"service.advertise-ipv6": {Update: true},
			},

			false,
		},
	}

	for _, tc := range testCases {
		s.Run(tc.name, func() {
			logger := logr.Discard()

			isDynamic, err := IsAllDynamicConfig(logger, tc.inputConf, "7.0.0")

			s.Assert().Nil(err)
			s.Assert().Equal(tc.expected, isDynamic)
		})
	}
}

func (s *AsConfigTestSuite) TestAsConfigGetExpandMap() {
	testCases := []struct {
		name     string
		inputMap map[string]interface{}
		expected Conf
	}{
		{
			"namespace context",
			map[string]interface{}{
				"logging": []Conf{
					{
						"name":         "/var/log/aerospike/aerospike.log",
						"aggr":         "INFO",
						"alloc":        "INFO",
						"appeal":       "INFO",
						"arenax":       "INFO",
						"as":           "INFO",
						"audit":        "INFO",
						"batch":        "INFO",
						"batch-sub":    "INFO",
						"bin":          "INFO",
						"clustering":   "INFO",
						"config":       "INFO",
						"drv_pmem":     "INFO",
						"drv_ssd":      "INFO",
						"exchange":     "INFO",
						"exp":          "INFO",
						"fabric":       "INFO",
						"flat":         "INFO",
						"geo":          "INFO",
						"hardware":     "INFO",
						"hb":           "INFO",
						"health":       "INFO",
						"hlc":          "INFO",
						"index":        "INFO",
						"info":         "INFO",
						"info-port":    "INFO",
						"key-busy":     "INFO",
						"migrate":      "INFO",
						"misc":         "INFO",
						"msg":          "INFO",
						"namespace":    "INFO",
						"nsup":         "INFO",
						"os":           "INFO",
						"particle":     "INFO",
						"partition":    "INFO",
						"proto":        "INFO",
						"proxy":        "INFO",
						"proxy-divert": "INFO",
						"query":        "INFO",
						"record":       "INFO",
						"roster":       "INFO",
						"rw":           "INFO",
						"rw-client":    "INFO",
						"secrets":      "INFO",
						"security":     "INFO",
						"service":      "INFO",
						"service-list": "INFO",
						"sindex":       "INFO",
						"skew":         "INFO",
						"smd":          "INFO",
						"socket":       "INFO",
						"storage":      "INFO",
						"tls":          "INFO",
						"truncate":     "INFO",
						"tsvc":         "INFO",
						"udf":          "INFO",
						"vault":        "INFO",
						"vmapx":        "INFO",
						"xdr":          "INFO",
						"xdr-client":   "INFO",
						"xmem":         "INFO",
					},
					{
						"name":         "console",
						"aggr":         "INFO",
						"alloc":        "INFO",
						"appeal":       "INFO",
						"arenax":       "INFO",
						"as":           "INFO",
						"audit":        "INFO",
						"batch":        "INFO",
						"batch-sub":    "INFO",
						"bin":          "INFO",
						"clustering":   "INFO",
						"config":       "INFO",
						"drv_pmem":     "INFO",
						"drv_ssd":      "INFO",
						"exchange":     "INFO",
						"exp":          "INFO",
						"fabric":       "INFO",
						"flat":         "INFO",
						"geo":          "INFO",
						"hardware":     "INFO",
						"hb":           "INFO",
						"health":       "INFO",
						"hlc":          "INFO",
						"index":        "INFO",
						"info":         "INFO",
						"info-port":    "INFO",
						"key-busy":     "INFO",
						"migrate":      "INFO",
						"misc":         "INFO",
						"msg":          "INFO",
						"namespace":    "INFO",
						"nsup":         "INFO",
						"os":           "INFO",
						"particle":     "INFO",
						"partition":    "INFO",
						"proto":        "INFO",
						"proxy":        "INFO",
						"proxy-divert": "INFO",
						"query":        "INFO",
						"record":       "INFO",
						"roster":       "INFO",
						"rw":           "INFO",
						"rw-client":    "INFO",
						"secrets":      "INFO",
						"security":     "INFO",
						"service":      "INFO",
						"service-list": "INFO",
						"sindex":       "INFO",
						"skew":         "INFO",
						"smd":          "INFO",
						"socket":       "INFO",
						"storage":      "INFO",
						"tls":          "INFO",
						"truncate":     "INFO",
						"tsvc":         "INFO",
						"udf":          "INFO",
						"vault":        "INFO",
						"vmapx":        "INFO",
						"xdr":          "INFO",
						"xdr-client":   "INFO",
						"xmem":         "INFO",
					},
				},
			},
			Conf{
				"logging": []Conf{
					{
						"name":         "/var/log/aerospike/aerospike.log",
						"aggr":         "INFO",
						"alloc":        "INFO",
						"appeal":       "INFO",
						"arenax":       "INFO",
						"as":           "INFO",
						"audit":        "INFO",
						"batch":        "INFO",
						"batch-sub":    "INFO",
						"bin":          "INFO",
						"clustering":   "INFO",
						"config":       "INFO",
						"drv_pmem":     "INFO",
						"drv_ssd":      "INFO",
						"exchange":     "INFO",
						"exp":          "INFO",
						"fabric":       "INFO",
						"flat":         "INFO",
						"geo":          "INFO",
						"hardware":     "INFO",
						"hb":           "INFO",
						"health":       "INFO",
						"hlc":          "INFO",
						"index":        "INFO",
						"info":         "INFO",
						"info-port":    "INFO",
						"key-busy":     "INFO",
						"migrate":      "INFO",
						"misc":         "INFO",
						"msg":          "INFO",
						"namespace":    "INFO",
						"nsup":         "INFO",
						"os":           "INFO",
						"particle":     "INFO",
						"partition":    "INFO",
						"proto":        "INFO",
						"proxy":        "INFO",
						"proxy-divert": "INFO",
						"query":        "INFO",
						"record":       "INFO",
						"roster":       "INFO",
						"rw":           "INFO",
						"rw-client":    "INFO",
						"secrets":      "INFO",
						"security":     "INFO",
						"service":      "INFO",
						"service-list": "INFO",
						"sindex":       "INFO",
						"skew":         "INFO",
						"smd":          "INFO",
						"socket":       "INFO",
						"storage":      "INFO",
						"tls":          "INFO",
						"truncate":     "INFO",
						"tsvc":         "INFO",
						"udf":          "INFO",
						"vault":        "INFO",
						"vmapx":        "INFO",
						"xdr":          "INFO",
						"xdr-client":   "INFO",
						"xmem":         "INFO",
					},
					{
						"name":         "console",
						"aggr":         "INFO",
						"alloc":        "INFO",
						"appeal":       "INFO",
						"arenax":       "INFO",
						"as":           "INFO",
						"audit":        "INFO",
						"batch":        "INFO",
						"batch-sub":    "INFO",
						"bin":          "INFO",
						"clustering":   "INFO",
						"config":       "INFO",
						"drv_pmem":     "INFO",
						"drv_ssd":      "INFO",
						"exchange":     "INFO",
						"exp":          "INFO",
						"fabric":       "INFO",
						"flat":         "INFO",
						"geo":          "INFO",
						"hardware":     "INFO",
						"hb":           "INFO",
						"health":       "INFO",
						"hlc":          "INFO",
						"index":        "INFO",
						"info":         "INFO",
						"info-port":    "INFO",
						"key-busy":     "INFO",
						"migrate":      "INFO",
						"misc":         "INFO",
						"msg":          "INFO",
						"namespace":    "INFO",
						"nsup":         "INFO",
						"os":           "INFO",
						"particle":     "INFO",
						"partition":    "INFO",
						"proto":        "INFO",
						"proxy":        "INFO",
						"proxy-divert": "INFO",
						"query":        "INFO",
						"record":       "INFO",
						"roster":       "INFO",
						"rw":           "INFO",
						"rw-client":    "INFO",
						"secrets":      "INFO",
						"security":     "INFO",
						"service":      "INFO",
						"service-list": "INFO",
						"sindex":       "INFO",
						"skew":         "INFO",
						"smd":          "INFO",
						"socket":       "INFO",
						"storage":      "INFO",
						"tls":          "INFO",
						"truncate":     "INFO",
						"tsvc":         "INFO",
						"udf":          "INFO",
						"vault":        "INFO",
						"vmapx":        "INFO",
						"xdr":          "INFO",
						"xdr-client":   "INFO",
						"xmem":         "INFO",
					},
				},
			},
		},
		{
			// expandKey must assign a single-segment key (no dot) directly into
			// the parent Conf. If it mistakenly runs processKey on the single
			// key, processKey creates an intermediate Conf node, which causes
			// the value to be wrapped: input["k"] = Conf{"k": val} instead of
			// input["k"] = val.
			"single-segment top-level scalar key",
			map[string]interface{}{
				"proto-fd-max": 15000,
			},
			Conf{
				"proto-fd-max": 15000,
			},
		},
		{
			// SplitKey returns an empty slice for an empty string key, which
			// previously caused a panic at keys[len(keys)-1]. expandKey must
			// guard against this and silently skip the entry.
			"empty string key does not panic",
			map[string]interface{}{
				"": 42,
			},
			Conf{},
		},
		{
			// Verify that single-segment and multi-segment keys are both
			// expanded correctly when they appear in the same flat map.
			"mixed single-segment and multi-segment keys",
			map[string]interface{}{
				"proto-fd-max": 15000,
				"service": map[string]interface{}{
					"threads": 4,
				},
			},
			Conf{
				"proto-fd-max": 15000,
				"service": Conf{
					"threads": 4,
				},
			},
		},
	}

	for _, tc := range testCases {
		s.Run(tc.name, func() {
			logger := logr.Discard()

			asConfig, err := NewMapAsConfig(logger, tc.inputMap)
			actual := asConfig.ToMap()

			s.Assert().Nil(err)
			s.Assert().Equal(tc.expected, *actual)
		})
	}
}

func (s *AsConfigTestSuite) TestOrderByMemoryLimitValidation() {
	testCases := []struct {
		value      string
		wantKeyErr bool
	}{
		{value: "0", wantKeyErr: false},
		{value: "1073741824", wantKeyErr: false},
		{value: "2G", wantKeyErr: false},
		{value: "2GB", wantKeyErr: true},
		{value: "-1", wantKeyErr: true},
		{value: "abc", wantKeyErr: true},
		{value: "1.5G", wantKeyErr: true},
		{value: "16384P", wantKeyErr: true},
	}

	for _, tc := range testCases {
		s.Run(tc.value, func() {
			confText := "service {\n\torder-by-memory-limit " + tc.value + "\n}\n"

			asConfig, err := FromConfFile(logr.Discard(), strings.NewReader(confText))
			s.Require().NoError(err)

			_, vErrs, err := asConfig.IsValid(logr.Discard(), "8.2.1")
			if err != nil {
				s.Require().ErrorIs(err, ErrConfigSchema)
			}

			var keyErrs []string

			for _, vErr := range vErrs {
				if strings.Contains(vErr.Field, "order-by-memory-limit") ||
					strings.Contains(vErr.Context, "order-by-memory-limit") {
					keyErrs = append(keyErrs, vErr.Field+": "+vErr.Description)
				}
			}

			stored := (*asConfig.GetFlatMap())["service.order-by-memory-limit"]

			if tc.wantKeyErr {
				s.Assert().NotEmpty(keyErrs,
					"expected a validation error on order-by-memory-limit=%s, got none (stored %v (%T))",
					tc.value, stored, stored)
			} else {
				s.Assert().Empty(keyErrs,
					"expected no validation error on order-by-memory-limit=%s (stored %v (%T))",
					tc.value, stored, stored)
			}
		})
	}
}

// An empty section below another one is a config like any other, in both formats.
func (s *AsConfigTestSuite) TestEmptyNestedSections() {
	const (
		yamlConf = `
service:
  cluster-name: test
logging:
  - name: console
    any: info
security:
  log: {}
network:
  service:
    port: 3000
  heartbeat:
    mode: mesh
    port: 3002
  fabric:
    port: 3001
namespaces:
  - name: ns.1
    replication-factor: 2
    geo2dsphere-within: {}
    storage-engine:
      type: memory
      data-size: 1073741824
`
		dotConf = `
service {
    cluster-name test
}
logging {
    console {
        context any info
    }
}
security {
    log {
    }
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
namespace ns.1 {
    replication-factor 2
    geo2dsphere-within {
    }
    storage-engine memory {
        data-size 1G
    }
}
`
	)

	for format, src := range map[Format]string{YAML: yamlConf, AeroConfig: dotConf} {
		s.Run(string(format), func() {
			conf, err := NewASConfigFromBytes(logr.Discard(), []byte(src), format)
			s.Require().NoError(err)

			valid, vErrs, err := conf.IsValid(logr.Discard(), "8.1.0")
			s.Require().NoError(err)
			s.Empty(vErrs)
			s.True(valid)

			expanded := *conf.ToMap()
			s.Equal(Conf{"log": Conf{}}, expanded["security"])
			s.Equal(Conf{}, expanded["namespaces"].([]Conf)[0]["geo2dsphere-within"])
			s.NotContains(expanded, "security.log")

			// Neither sets anything, so neither is written.
			written := conf.ToConfFile()
			s.Contains(written, "\nsecurity {\n}\n")
			s.NotContains(written, "geo2dsphere-within")
		})
	}
}

// Sections next to and inside an empty one are kept.
func (s *AsConfigTestSuite) TestExpandEmptySections() {
	flat := Conf{
		"security":                             Conf{},
		"security.ldap":                        Conf{},
		"security.log.report-violation":        true,
		"mod-lua":                              Conf{},
		"namespaces.{a.b}.<index>":             0,
		"namespaces.{a.b}.name":                "a.b",
		"namespaces.{a.b}.geo2dsphere-within":  Conf{},
		"namespaces.{a.b}.storage-engine.type": "memory",
		"namespaces.{a.b}.sets.{s}.<index>":    0,
		"namespaces.{a.b}.sets.{s}.name":       "s",
		"network.service.port":                 3000,
		"network.heartbeat":                    Conf{},
	}

	s.Equal(Conf{
		"security": Conf{"ldap": Conf{}, "log": Conf{"report-violation": true}},
		"mod-lua":  Conf{},
		"namespaces": []Conf{{
			"name":               "a.b",
			"geo2dsphere-within": Conf{},
			"storage-engine":     Conf{"type": "memory"},
			"sets":               []Conf{{"name": "s"}},
		}},
		"network": Conf{"service": Conf{"port": 3000}, "heartbeat": Conf{}},
	}, expandConf(logr.Discard(), &flat, sep))
}

// The server turns security and LDAP on when their sections are there.
func (s *AsConfigTestSuite) TestWriteEmptySections() {
	conf, err := NewMapAsConfig(logr.Discard(), Conf{"security": Conf{"ldap": Conf{}, "log": Conf{}}})
	s.Require().NoError(err)
	s.Equal("\nsecurity {\n\n    ldap {\n    }\n}\n", conf.ToConfFile())
}

// From 5.7.0 on, the server doesn't start with an empty ldap section.
func (s *AsConfigTestSuite) TestEmptyLDAPSection() {
	const rest = `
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
    storage-engine device {
        file /opt/aerospike/data/test.dat
        filesize 1G
    }
}
`

	testCases := []struct {
		name, version, security string
		valid                   bool
	}{
		{"empty", "8.2.0", "security {\n ldap {\n }\n}\n", false},
		{"empty, next to others", "8.2.0", "security {\n enable-quotas true\n ldap {\n }\n log {\n }\n}\n", false},
		{"empty, first version", "5.7.0", "security {\n ldap {\n }\n}\n", false},
		{"not empty", "8.2.0", "security {\n ldap {\n  server ldap://a\n }\n}\n", true},
		{"no ldap", "8.2.0", "security {\n}\n", true},
		// enable-ldap turned LDAP on.
		{"empty, before", "5.6.0", "security {\n ldap {\n }\n}\n", true},
	}

	for _, tc := range testCases {
		s.Run(tc.name, func() {
			conf, err := NewASConfigFromBytes(logr.Discard(), []byte(tc.security+rest), AeroConfig)
			s.Require().NoError(err)

			valid, vErrs, err := conf.IsValid(logr.Discard(), tc.version)

			// The other settings aren't valid for every version.
			vErrs = slices.DeleteFunc(vErrs, func(v *ValidationErr) bool { return v.Context != "(root).security.ldap" })

			if tc.valid {
				s.Empty(vErrs)
				return
			}

			s.False(valid)
			s.Require().ErrorIs(err, ErrConfigSchema)
			s.Require().Len(vErrs, 1)
			s.Equal("required", vErrs[0].ErrType)
		})
	}
}

// The logging section is optional.
func (s *AsConfigTestSuite) TestLoggingSection() {
	const rest = `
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
}
`

	testCases := []struct {
		name, logging string
		expected      any // nil if the config has no logging.
	}{
		{name: "none"},
		{name: "empty", logging: "logging {\n}\n"},
		{
			name:     "one sink",
			logging:  "logging {\n    console {\n        context any info\n    }\n}\n",
			expected: []Conf{{"name": "console", "any": "info"}},
		},
	}

	for _, tc := range testCases {
		s.Run(tc.name, func() {
			conf, err := NewASConfigFromBytes(logr.Discard(), []byte(tc.logging+rest), AeroConfig)
			s.Require().NoError(err)

			valid, vErrs, err := conf.IsValid(logr.Discard(), "8.1.0")
			s.Require().NoError(err)
			s.Empty(vErrs)
			s.True(valid)

			logging, ok := (*conf.ToMap())["logging"]
			s.Equal(tc.expected != nil, ok)
			s.Equal(tc.expected, logging)
		})
	}
}

func TestAsConfigTestSuiteSuite(t *testing.T) {
	suite.Run(t, new(AsConfigTestSuite))
}
