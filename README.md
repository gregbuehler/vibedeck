# VibeDeck

`vibedeckd` is a headless, self-hosted control plane for an Elgato Stream Deck+.
It is intended for servers: configure it over SSH or through its browser UI, run it
as a service, and let keys, dials, touch-strip gestures, and webhooks invoke local
commands or remote HTTP endpoints.

## Current vertical slice

- Local-only web configurator at `http://127.0.0.1:8717`
- JSON configuration with atomic writes
- Inbound webhooks: `POST /api/v1/webhooks/{event}`
- Outbound webhooks and local commands as actions
- A hardware-event endpoint used by device adapters:
  `POST /api/v1/events` with `{ "control": "key", "index": 0, "event": "press" }`
- First-class bindings for keys, dials, and touch-strip events
- A Stream Deck+ HID adapter that sends physical control events to the daemon
- VibeDeck-native extension packages; see [plugin format v1](docs/plugin-format-v1.md)
- Explicit client/capability binding invariant; see [pages and bindings](docs/pages-and-bindings.md)
- Built-in Stock Watchlist plugin with page-scoped dynamic feedback; see [stock watchlist](docs/stock-watchlist.md)
- Built-in Codex Quota widget with quota usage, reset countdown, and estimated burn rate; see [Codex quota](docs/codex-quota.md)
- Built-in World Clock dial that rotates through Pacific, Eastern, and Zulu time; see [world clock](docs/world-clock.md)
- Built-in Weather dial that rotates through Beaverton, Costa Mesa, and Grenada; see [weather](docs/weather.md)
- Built-in System Diagnostics capture button for collecting recent host, kernel, SSH, network, and VibeDeck logs; see [system diagnostics](docs/system-diagnostics.md)

VibeDeck packages are intentionally distinct from Elgato Marketplace bundles.
Marketplace plugins target the Elgato desktop host on macOS and Windows; VibeDeck
uses a Linux-first, explicitly trusted package format instead.

## Run

```bash
go run ./cmd/vibedeckd -config ./data/config.json
```

The server listens only on loopback by default. Reach it remotely through SSH:

```bash
ssh -L 8717:127.0.0.1:8717 host
```

Then open `http://localhost:8717` locally.

To bind to the network, provide a private bearer-token file. The UI asks for this
token once and retains it only for the browser session:

```bash
vibedeckd -listen 0.0.0.0:8717 -token-file /path/to/token
```

## Run as a service

```bash
make install-user-services
make install-udev-rule
loginctl enable-linger "$USER"
```

The adapter reconnects automatically when the Stream Deck+ is unplugged and
reconnected. Its logs are available through `journalctl --user -u vibedeckd-hid`.

## Example webhook

```bash
curl -X POST http://127.0.0.1:8717/api/v1/webhooks/deploy-complete
```

## Next implementation steps

1. Preserve dial direction/magnitude and touch coordinates in hardware events.
2. Add a sandboxed VibeDeck extension runner with declared permissions.
3. Add package signing and per-extension configuration schemas.
4. Package releases and document a reverse-proxy deployment.

## License

VibeDeck is licensed under the [MIT License](LICENSE).
