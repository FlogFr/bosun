# Run outside a cluster

Bosun is one static binary. It can run on any Linux host (`amd64` or
`arm64`), as a binary or a container, and front a cluster it does not run in.

Outside a cluster, `upstream.server` is required, with one credential: see
[Talos](talos.md) or [Amazon EKS](eks.md) to create it. Without
`upstream.server`, Bosun refuses to start outside a Kubernetes pod.

## Example configuration

```yaml
# /etc/bosun/config.yaml
listen:
  address: ":8443"
  tlsCertFile: /etc/bosun/tls/tls.crt
  tlsKeyFile: /etc/bosun/tls/tls.key
health:
  # Keep the health checks on the host.
  address: "127.0.0.1:8081"
identityProviders:
  - name: keycloak
    issuerURL: https://sso.example.com/realms/acme
    clientID: kubernetes
upstream:
  server: https://203.0.113.10:6443
  caFile: /etc/bosun/upstream/ca.crt
  tokenFile: /etc/bosun/upstream/token
```

## As a container

The image runs as the user `65532`: make the files readable by it.

```sh
sudo chown -R 65532:65532 /etc/bosun
docker run -d --name bosun --restart unless-stopped \
  -p 8443:8443 -v /etc/bosun:/etc/bosun:ro \
  ghcr.io/flogfr/bosun:v0.1.0 --config /etc/bosun/config.yaml
```

## As a systemd service

Download the binary of a release ([Download a release](releases.md)) or build
it ([Build from source](build.md)), copy it to `/usr/local/bin/bosun`, and
create a user for it:

```sh
sudo useradd --system --no-create-home --shell /usr/sbin/nologin bosun
sudo chown -R bosun:bosun /etc/bosun
```

```ini
# /etc/systemd/system/bosun.service
[Unit]
Description=Bosun, gateway for the Kubernetes API
Wants=network-online.target
After=network-online.target

[Service]
User=bosun
ExecStart=/usr/local/bin/bosun --config /etc/bosun/config.yaml
Restart=on-failure
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
CapabilityBoundingSet=

[Install]
WantedBy=multi-user.target
```

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now bosun
journalctl -u bosun -f
```

To listen on a port below 1024, such as `443`, give the service
`AmbientCapabilities=CAP_NET_BIND_SERVICE` and
`CapabilityBoundingSet=CAP_NET_BIND_SERVICE`.

## Check that it works

```console
$ curl -s http://127.0.0.1:8081/readyz
ok
```

`/readyz` answers `200` once Bosun has the signing keys of every identity
provider and its credential for the API server, and `503` otherwise.
