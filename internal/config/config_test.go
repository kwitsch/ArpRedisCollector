package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var required = []string{"ARC_REDIS_ADDRESS=192.168.100.100:6379", "ARC_ARP_SUBNET_1=192.168.100.0/24"}

func noSecrets(t *testing.T) string {
	t.Helper()

	return filepath.Join(t.TempDir(), "missing")
}

func TestDefaults(t *testing.T) {
	t.Parallel()

	got, err := Load(append([]string{"PATH=/bin", "ARC_ARP_TIMEOUT=", "ARC_VERBOSE= "}, required...), noSecrets(t))
	if err != nil {
		t.Fatal(err)
	}

	want := &Config{
		Redis: Redis{Address: "192.168.100.100:6379", Attempts: 3, Cooldown: time.Second},
		ARP: ARP{
			Subnets:  []netip.Prefix{netip.MustParsePrefix("192.168.100.0/24")},
			Interval: 5 * time.Minute,
			Timeout:  200 * time.Millisecond,
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestAllSettings(t *testing.T) {
	t.Parallel()

	got, err := Load([]string{
		"ARC_VERBOSE=True",
		"ARC_REDIS_ADDRESS=redis:6379",
		"ARC_REDIS_USERNAME=user",
		"ARC_REDIS_PASSWORD=pass=word_1",
		"ARC_REDIS_DATABASE=2",
		"ARC_REDIS_ATTEMPTS=7",
		"ARC_REDIS_COOLDOWN=3s",
		"ARC_ARP_INTERVALL=1m",
		"ARC_ARP_TIMEOUT=1s",
		"ARC_ARP_STATICTABLE=true",
		"ARC_ARP_SUBNET_10=10.0.0.0/8",
		"ARC_ARP_SUBNET_2=192.168.0.17/24",
	}, noSecrets(t))
	if err != nil {
		t.Fatal(err)
	}

	want := &Config{
		Verbose: true,
		Redis: Redis{
			Address: "redis:6379", Username: "user", Password: "pass=word_1", Database: 2,
			Attempts: 7, Cooldown: 3 * time.Second,
		},
		ARP: ARP{
			Subnets:     []netip.Prefix{netip.MustParsePrefix("192.168.0.0/24"), netip.MustParsePrefix("10.0.0.0/8")},
			Interval:    time.Minute,
			Timeout:     time.Second,
			StaticTable: true,
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestSecrets(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for name, value := range map[string]string{
		"ARC_REDIS_PASSWORD": "from secret\n",
		"ARC_REDIS_USERNAME": "",
		"OTHER":              "ignored",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Mkdir(filepath.Join(dir, "ARC_DIR"), 0o700); err != nil {
		t.Fatal(err)
	}

	got, err := Load(append([]string{"ARC_REDIS_PASSWORD=from env", "ARC_REDIS_USERNAME=user"}, required...), dir)
	if err != nil {
		t.Fatal(err)
	}

	if got.Redis.Password != "from secret" || got.Redis.Username != "user" {
		t.Errorf("got %+v", got.Redis)
	}
}

func TestUnreadableSecret(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.Symlink("missing", filepath.Join(dir, "ARC_REDIS_PASSWORD")); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(required, dir); err == nil || !strings.Contains(err.Error(), "ARC_REDIS_PASSWORD") {
		t.Errorf("got error %v", err)
	}
}

func TestInvalidValues(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		environ []string
		want    string
	}{
		"no address":       {required[1:], "ARC_REDIS_ADDRESS"},
		"no subnet":        {required[:1], "ARC_ARP_SUBNET_1"},
		"invalid subnet":   {append(slices.Clone(required), "ARC_ARP_SUBNET_2=192.168.0.0"), "ARC_ARP_SUBNET_2"},
		"interval unit":    {append(slices.Clone(required), "ARC_ARP_INTERVALL=300"), "intervall"},
		"zero interval":    {append(slices.Clone(required), "ARC_ARP_INTERVALL=0s"), "ARC_ARP_INTERVALL"},
		"negative timeout": {append(slices.Clone(required), "ARC_ARP_TIMEOUT=-1s"), "ARC_ARP_TIMEOUT"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if _, err := Load(test.environ, noSecrets(t)); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got error %v, want one that names %q", err, test.want)
			}
		})
	}
}
