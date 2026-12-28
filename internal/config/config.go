// Package config reads the settings of the collector from environment variables and Docker secrets.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/knadh/koanf/providers/env/v2"
	"github.com/knadh/koanf/v2"
)

const (
	// SecretsDir is where Docker mounts the secrets of a service.
	SecretsDir = "/run/secrets"

	prefix = "ARC_"
)

// Config holds all settings.
type Config struct {
	Redis   Redis
	ARP     ARP
	Verbose bool
}

// Redis configures the connection to the server that stores the ARP table. The
// koanf tags name the environment variables: redis, address is ARC_REDIS_ADDRESS.
type Redis struct {
	Address  string `koanf:"address"`
	Username string `koanf:"username"`
	Password string `koanf:"password"`
	Database int    `koanf:"database"`
	// Attempts and Cooldown limit how long the start waits for the server.
	Attempts int           `koanf:"attempts"`
	Cooldown time.Duration `koanf:"cooldown"`
}

// ARP configures what is collected.
type ARP struct {
	// Subnets selects the local networks: one is used when it holds the own address in it.
	Subnets []netip.Prefix
	// Interval is the pause between two sweeps.
	Interval time.Duration
	// Timeout is the time a host has to answer.
	Timeout time.Duration
	// StaticTable stores the entries without an expiry.
	StaticTable bool
}

// Load reads the configuration from environ, which has the format of os.Environ,
// and from the files in secretsDir. A secret takes precedence over a variable.
func Load(environ []string, secretsDir string) (*Config, error) {
	secrets, err := readSecrets(secretsDir)
	if err != nil {
		return nil, err
	}

	k := koanf.New(".")

	provider := env.Provider(".", env.Opt{
		Prefix:      prefix,
		EnvironFunc: func() []string { return slices.Concat(environ, secrets) },
		TransformFunc: func(key, value string) (string, any) {
			// An empty variable counts as unset, as in a compose file with ${VAR:-}.
			value = strings.TrimSpace(value)
			if value == "" {
				return "", nil
			}

			return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(key, prefix)), "_", "."), value
		},
	})
	if err := k.Load(provider, nil); err != nil {
		return nil, fmt.Errorf("read environment: %w", err)
	}

	raw := struct {
		Redis Redis `koanf:"redis"`
		ARP   struct {
			Subnets map[int]string `koanf:"subnet"`
			// The misspelled name is the public one.
			Interval    time.Duration `koanf:"intervall"`
			Timeout     time.Duration `koanf:"timeout"`
			StaticTable bool          `koanf:"statictable"`
		} `koanf:"arp"`
		Verbose bool `koanf:"verbose"`
	}{}
	raw.Redis.Attempts = 3
	raw.Redis.Cooldown = time.Second
	raw.ARP.Interval = 5 * time.Minute
	raw.ARP.Timeout = 200 * time.Millisecond

	if err := k.Unmarshal("", &raw); err != nil {
		return nil, fmt.Errorf("parse %s* settings: %w", prefix, err)
	}

	switch {
	case raw.Redis.Address == "":
		return nil, fmt.Errorf("%sREDIS_ADDRESS has to be set", prefix)
	case len(raw.ARP.Subnets) == 0:
		return nil, fmt.Errorf("%sARP_SUBNET_1 has to be set", prefix)
	case raw.ARP.Interval <= 0:
		return nil, fmt.Errorf("%sARP_INTERVALL: %s is not a positive duration", prefix, raw.ARP.Interval)
	case raw.ARP.Timeout <= 0:
		return nil, fmt.Errorf("%sARP_TIMEOUT: %s is not a positive duration", prefix, raw.ARP.Timeout)
	}

	c := &Config{
		Redis:   raw.Redis,
		ARP:     ARP{Interval: raw.ARP.Interval, Timeout: raw.ARP.Timeout, StaticTable: raw.ARP.StaticTable},
		Verbose: raw.Verbose,
	}

	for _, n := range slices.Sorted(maps.Keys(raw.ARP.Subnets)) {
		subnet, err := netip.ParsePrefix(raw.ARP.Subnets[n])
		if err != nil {
			return nil, fmt.Errorf("%sARP_SUBNET_%d: %w", prefix, n, err)
		}

		c.ARP.Subnets = append(c.ARP.Subnets, subnet.Masked())
	}

	return c, nil
}

// readSecrets returns the secrets with the prefix of the settings in the format of os.Environ.
func readSecrets(dir string) ([]string, error) {
	files, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("read secrets: %w", err)
	}

	var secrets []string

	for _, file := range files {
		if file.IsDir() || !strings.HasPrefix(file.Name(), prefix) {
			continue
		}

		value, err := fs.ReadFile(os.DirFS(dir), file.Name())
		if err != nil {
			return nil, fmt.Errorf("read secret from %s: %w", dir, err)
		}

		secrets = append(secrets, file.Name()+"="+string(value))
	}

	return secrets, nil
}
