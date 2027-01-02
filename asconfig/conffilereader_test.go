package asconfig

import (
	"bufio"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/go-logr/logr"
)

func TestProcessBenchmarkFlagWithoutValue(t *testing.T) {
	for _, key := range BenchmarkConfigs {
		t.Run(key, func(t *testing.T) {
			scanner := bufio.NewScanner(strings.NewReader(key))

			conf, err := process(logr.Discard(), scanner, Conf{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if conf[key] != true {
				t.Errorf("expected %s=true, got %v", key, conf[key])
			}
		})
	}
}

func TestProcessOrderByMemoryLimitSizeSuffix(t *testing.T) {
	testCases := []struct {
		input    string
		expected uint64
	}{
		{input: "0", expected: 0},
		{input: "1073741824", expected: 1073741824},
		{input: "128M", expected: 134217728},
		{input: "2G", expected: 2147483648},
		{input: "1T", expected: 1099511627776},
	}

	for _, tc := range testCases {
		t.Run(tc.input, func(t *testing.T) {
			scanner := bufio.NewScanner(strings.NewReader("order-by-memory-limit " + tc.input))

			conf, err := process(logr.Discard(), scanner, Conf{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			got := conf["order-by-memory-limit"]
			if got != tc.expected {
				t.Errorf("expected order-by-memory-limit=%d (uint64), got %v (%T)", tc.expected, got, got)
			}
		})
	}
}

func TestProcessOrderByMemoryLimitMalformed(t *testing.T) {
	inputs := []string{
		"-1",
		"abc",
		"G",
		"2X",
		"2GB",
		"1.5G",
		"0x10",
		"+1073741824",
		"1e9",
		"1073741824.0",
		"16384P",
		"16385P",
		"18446744073709551616",
	}

	for _, input := range inputs {
		t.Run(input, func(t *testing.T) {
			scanner := bufio.NewScanner(strings.NewReader("order-by-memory-limit " + input))

			conf, err := process(logr.Discard(), scanner, Conf{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			got := conf["order-by-memory-limit"]
			if got != input {
				t.Errorf("expected order-by-memory-limit=%q (string), got %v (%T)", input, got, got)
			}
		})
	}
}

func TestProcessDefaultTTL(t *testing.T) {
	testCases := []struct {
		input    string
		expected any
	}{
		{input: "0", expected: uint64(0)},
		{input: "40", expected: uint64(40)},
		{input: "1d", expected: uint64(86400)},
		{input: "-1", expected: int64(-1)},
		{input: "-2", expected: int64(-2)},
		{input: "-1d", expected: "-1d"},
		{input: "abc", expected: "abc"},
	}

	for _, tc := range testCases {
		t.Run(tc.input, func(t *testing.T) {
			scanner := bufio.NewScanner(strings.NewReader("default-ttl " + tc.input))

			conf, err := process(logr.Discard(), scanner, Conf{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			got := conf["default-ttl"]
			if got != tc.expected {
				t.Errorf("expected default-ttl=%v (%T), got %v (%T)", tc.expected, tc.expected, got, got)
			}
		})
	}
}

func TestSetDefaultTTLMinusOneDynamicUpdate(t *testing.T) {
	const key = "namespaces.{test}.sets.{s1}.default-ttl"

	log := logr.Discard()
	flatConf := func(ttl string) Conf {
		src := "namespace test {\n  replication-factor 2\n  set s1 {\n    default-ttl " + ttl + "\n  }\n}\n"

		c, err := NewASConfigFromBytes(log, []byte(src), AeroConfig)
		if err != nil {
			t.Fatalf("parse default-ttl %s: %v", ttl, err)
		}

		return *c.GetFlatMap()
	}

	for _, current := range []string{"3600", "0"} {
		t.Run("from "+current, func(t *testing.T) {
			diff, err := ConfDiff(log, flatConf("-1"), flatConf(current), true, "8.2.1")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if got := diff[key][Update]; got != int64(-1) {
				t.Fatalf("expected update to int64(-1), got %v (%T) in %v", got, got, diff)
			}

			cmds, err := CreateSetConfigCmdListWithBuildVersion(log, diff, nil, nil, "8.2.1.0")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			want := "set-config:context=namespace;namespace=test;set=s1;default-ttl=-1"
			if len(cmds) != 1 || cmds[0] != want {
				t.Errorf("expected [%s], got %v", want, cmds)
			}
		})
	}
}

func TestProcessLoggingContext(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected Conf
		wantErr  bool
	}{
		{
			name:     "context with level",
			input:    "context any info",
			expected: Conf{"any": "info"},
		},
		{
			name:    "context without level",
			input:   "context any",
			wantErr: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			scanner := bufio.NewScanner(strings.NewReader(tc.input))

			conf, err := process(logr.Discard(), scanner, Conf{})
			if tc.wantErr {
				if !errors.Is(err, ErrConfigParse) {
					t.Fatalf("expected %v, got %v", ErrConfigParse, err)
				}

				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			for k, v := range tc.expected {
				if conf[k] != v {
					t.Errorf("expected %s=%v, got %v", k, v, conf[k])
				}
			}
		})
	}
}

// The server splits a line at any whitespace.
func TestProcessWhitespaceInLines(t *testing.T) {
	want := Conf{
		"service": Conf{"proto-fd-max": int64(15000)},
		"namespace": []Conf{{
			"name":               "test",
			"replication-factor": int64(2),
			"storage-engine":     Conf{"type": "memory", "data-size": uint64(1073741824)},
		}, {
			"name": "shadow",
			"storage-engine": Conf{
				"type":   "device",
				"device": []string{"/dev/nvme0n1:/dev/sdf"},
			},
		}},
		"logging": []Conf{{"name": "console", "any": "info"}},
	}

	for name, space := range map[string]string{
		"space":         " ",
		"spaces":        "   ",
		"tab":           "\t",
		"tabs":          "\t\t",
		"tab and space": "\t ",
		"space and tab": " \t",
	} {
		t.Run(name, func(t *testing.T) {
			src := strings.ReplaceAll(`service_{
proto-fd-max_15000
}
namespace_test_{
replication-factor_2_# a_comment
storage-engine_memory_{
data-size_1G
}
}
namespace_shadow_{
storage-engine_device_{
device_/dev/nvme0n1_/dev/sdf
}
}
logging_{
console_{
context_any_info
}
}
`, "_", space)

			got, err := process(logr.Discard(), bufio.NewScanner(strings.NewReader(src)), Conf{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if !reflect.DeepEqual(got, want) {
				t.Errorf("expected %v, got %v", want, got)
			}
		})
	}
}

// The server takes it for a part of the name.
func TestProcessNoBreakSpace(t *testing.T) {
	scanner := bufio.NewScanner(strings.NewReader("proto-fd-max\u00a015000"))

	if conf, err := process(logr.Discard(), scanner, Conf{}); !errors.Is(err, ErrConfigParse) {
		t.Errorf("expected %v, got %v and %v", ErrConfigParse, err, conf)
	}
}
