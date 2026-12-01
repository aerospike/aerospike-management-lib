package asconfig

import (
	"bufio"
	"errors"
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
