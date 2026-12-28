# ArpRedisCollector

[![Publish](https://github.com/kwitsch/ArpRedisCollector/actions/workflows/publish.yml/badge.svg)](https://github.com/kwitsch/ArpRedisCollector/actions/workflows/publish.yml)

Asks every host of the local networks for its MAC address with ARP and stores the result in Redis. The table answers which IPv4 address a MAC address has at the moment, for example for [TinyMacDns](https://github.com/kwitsch/TinyMacDns), a DNS server that finds hosts by their MAC address.

It ships as a small static container image for `amd64`, `arm64`, `arm/v7` and `arm/v6`.

## Quick start

```yaml
services:
  redis:
    image: redis:8-alpine
    restart: unless-stopped
    ports:
      - "127.0.0.1:6379:6379"

  collector:
    image: ghcr.io/kwitsch/arprediscollector
    restart: unless-stopped
    network_mode: host
    cap_drop: [ALL]
    cap_add: [NET_RAW]
    environment:
      ARC_REDIS_ADDRESS: 127.0.0.1:6379
      ARC_ARP_SUBNET_1: 192.168.0.0/24
```

```bash
docker compose up -d
docker compose exec redis redis-cli get 1a:2b:3c:4d:2a:4b
```

The collector needs the network of the host, because ARP only reaches the network it is connected to.

## Image tags

| Tag         | Content                                                      |
| ----------- | ------------------------------------------------------------ |
| `edge`      | latest state of the branch `development`                     |
| `<version>` | release with the git tag of the same name, for example `v1.1` |
| `latest`    | most recent release                                          |

## Configuration

The collector is configured with environment variables. An empty variable counts as unset. A value that cannot be read, such as a duration without a unit, stops the collector at startup with an error message.

| Variable              | Default  | Description                                                                 |
| --------------------- | -------- | --------------------------------------------------------------------------- |
| `ARC_REDIS_ADDRESS`   | required | address of the Redis server as `host:port`                                  |
| `ARC_REDIS_USERNAME`  |          | user name for Redis                                                         |
| `ARC_REDIS_PASSWORD`  |          | password for Redis                                                          |
| `ARC_REDIS_DATABASE`  | `0`      | number of the Redis database                                                |
| `ARC_REDIS_ATTEMPTS`  | `3`      | attempts to connect to Redis at startup; the collector stops when all fail  |
| `ARC_REDIS_COOLDOWN`  | `1s`     | pause between two of these attempts                                         |
| `ARC_ARP_SUBNET_<n>`  | required | selects the local networks as CIDR, for example `192.168.0.0/24`            |
| `ARC_ARP_INTERVALL`   | `5m`     | pause between two sweeps                                                    |
| `ARC_ARP_TIMEOUT`     | `200ms`  | time a host has to answer                                                   |
| `ARC_ARP_STATICTABLE` | `false`  | store the entries without an expiry                                         |
| `ARC_VERBOSE`         | `false`  | debug log with every request                                                |

- `<n>` is any unique number. At least one subnet is required.
- Durations need a unit, for example `90s` or `5m`.
- Every setting can also be a Docker secret: a file in `/run/secrets` with the name of the variable. It takes precedence over the variable.

## How it collects

- A network interface is used when its first IPv4 address is in one of the subnets. The sweep then covers the whole network of that interface, even if the configured subnet is smaller. Interfaces without a MAC address, such as tunnels, are skipped.
- The hosts are asked one after the other. A host that does not answer costs the timeout: a `/24` network takes up to 51 seconds, a `/16` network more than 3.5 hours.
- The own address of the machine is stored as well.
- Networks are read at startup. Restart the collector after a change of the interfaces.

## Redis format

| Key                                                                    | Value                                    | Expiry                         |
| ---------------------------------------------------------------------- | ---------------------------------------- | ------------------------------ |
| MAC address in lower case with colons, for example `1a:2b:3c:4d:2a:4b` | IPv4 address, for example `192.168.0.10` | ten times `ARC_ARP_INTERVALL` |

If ten intervals are shorter than two complete rounds of sweep and pause, as in large networks, the entries live for two rounds. With `ARC_ARP_STATICTABLE` they never expire. The keys have no prefix, so use a separate database if the Redis server has other users.

A MAC address with several IPv4 addresses has one entry with the address that answered last.

## Notes on operation

- `CAP_NET_RAW` is the only capability the collector needs. Docker grants it by default to a root process, therefore the image runs as root. `CAP_NET_ADMIN`, which earlier versions of this document asked for, is not needed.
- With `cap_drop: [ALL]`, a Docker secret must be readable for its owner `root` or for everyone.
- Exit codes: `1` invalid configuration, `2` Redis not reachable at startup, `3` no matching network or no permission for the ARP socket.

## Development

Requires the Go version from `go.mod`.

```bash
go test ./...
golangci-lint run
docker build -t arprediscollector .
.github/scripts/smoke-test.sh arprediscollector
```

[AGENTS.md](AGENTS.md) describes the structure and the rules of the repository.

## License

[Apache License 2.0](LICENSE)
