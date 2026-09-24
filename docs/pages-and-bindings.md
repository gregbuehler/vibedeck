# Pages and bindings

Pages are visual organization and navigation only. They never implicitly select a
client, capability, or execution context.

Every non-local control binding is self-contained and explicitly identifies its
target client, capability, and operation:

```json
{
  "page": "home",
  "control": "dial",
  "index": 0,
  "event": "turn",
  "action": {
    "kind": "capability",
    "client": "macbook-foo",
    "capability": "audio.default-output.volume",
    "operation": "adjust"
  }
}
```

This permits a page to mix controls from multiple machines, preserves a binding's
meaning when it is copied or moved, and makes feedback routing unambiguous.

The configurator flow for capability bindings is **Action → Client → Capability →
Operation**. A future page-level target may be offered only as a creation shortcut;
the saved binding must always contain the resolved client identifier.

## Page navigation

Pages define a layout of keys, dials, touch-strip regions, and navigation actions.
They do not carry hidden execution state. A navigation binding changes the current
page; a capability binding invokes its explicit action target.
