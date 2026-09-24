# VibeDeck client protocol v1

`vibedeck-client` is an outbound-connecting machine agent. The daemon owns the
physical deck and profiles; clients advertise explicitly approved capabilities.

## Transport and identity

Clients maintain an outbound WebSocket to the daemon. Production enrollment uses a
one-time code to issue a per-client key or certificate; client traffic must not use
the administrator bearer token. The temporary daemon registration endpoint exists
only to develop the registry before the client is implemented.

## Registration

```json
{
  "id": "macbook-foo",
  "displayName": "MacBook Foo",
  "platform": "macos",
  "capabilities": [
    {"id":"audio.default-output.volume","name":"Volume","kind":"number","unit":"percent","writable":true},
    {"id":"audio.default-output.mute","name":"Mute","kind":"boolean","writable":true}
  ]
}
```

Capability IDs are stable identifiers. The initial kinds are `number`, `boolean`,
and `command`. Clients only expose capabilities their local operator has enabled.

## Future messages

`command` carries a daemon-issued command ID, target capability, operation, and
input data. `result` acknowledges the command. `state` publishes a new value and
feedback metadata. Dial rotation is forwarded with its signed delta and held state.
