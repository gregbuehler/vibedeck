# VibeDeck plugin format v1

VibeDeck extensions are administrator-installed packages. They are not Stream Deck
Marketplace plugins and do not emulate Elgato's desktop SDK. v1 packages provide
declarative HTTP/webhook actions; they do not execute package-supplied code.

## Package

A package is a ZIP archive with the `.vibedeck-plugin` extension. It contains one
top-level `manifest.json`, optional assets, and an optional implementation:

```text
example.vibedeck-plugin
├── manifest.json
├── README.md
├── assets/
└── runner/                 # reserved for a future sandboxed runtime
```

Archives must not contain absolute paths or path traversal entries. VibeDeck only
installs packages that an administrator explicitly uploads.

## Manifest

```json
{
  "format": "vibedeck.plugin/v1",
  "id": "org.example.deploy-controls",
  "name": "Deploy Controls",
  "version": "1.0.0",
  "description": "Actions for the deployment pipeline.",
  "permissions": ["network"],
  "actions": [
    {
      "id": "restart-api",
      "name": "Restart API",
      "controls": ["key"],
      "settings": {
        "type": "object",
        "properties": {
          "service": {"type": "string"}
        },
        "required": ["service"]
      },
      "handler": {
        "kind": "http",
        "method": "POST",
        "url": "https://deploy.example.invalid/api/services/${settings.service}/restart"
      }
    }
  ]
}
```

Required fields are `format`, `id`, `name`, `version`, and `actions`. The format is
always `vibedeck.plugin/v1`; IDs use lower-case reverse-DNS notation. Supported
control names are `key`, `dial`, and `touchscreen`.

`permissions` declares the capabilities the extension requests. Declarative v1
actions may use only `http` or `webhook` handlers. `${settings.name}` placeholders
in URLs, bodies, and header values are filled from the action instance's settings.
The package itself contains no executable code.

## Compatibility policy

The VibeDeck API is event-based and platform-neutral. Windows DLLs, macOS binaries,
and Elgato `.streamDeckPlugin` packages are intentionally outside this format.

## Constrained WASM actions

A package may replace declarative handlers with one WebAssembly module:

```json
"runtime": {
  "kind": "wasm",
  "module": "runner/plugin.wasm",
  "entrypoint": "vibedeck_handle"
}
```

The module must export linear `memory`, `vibedeck_alloc(size: i32) -> i32`, and its
configured entrypoint `(input_ptr: i32, input_len: i32) -> i64`. The input is JSON:
`{"action":"action-id","settings":{...}}`. The return value packs the output
pointer in its high 32 bits and the output length in its low 32 bits. Output is a
JSON VibeDeck action and is limited to `http` or `webhook` kinds.

VibeDeck instantiates the module without WASI or any host imports. It has a two
second execution budget and no direct filesystem, process, or network access.
