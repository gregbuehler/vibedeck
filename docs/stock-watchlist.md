# Stock Watchlist (first-party plugin)

Stock Watchlist is a trusted, daemon-provided VibeDeck plugin. It periodically
retrieves quotes and renders a symbol, latest price, and daily percentage change
as page-scoped dynamic feedback on keys, dials, or the touch strip.

It is intentionally not a package-supplied WASM extension: market data needs
network access and a refresh lifecycle, whereas the WASM runtime has neither.

## Provider and credential

The first adapter is `finnhub`. Set its API key through the protected API; the
key is written to `secrets.json` alongside the daemon configuration with mode
`0600`, and is never returned by the API or included in `config.json`.

```bash
API=http://127.0.0.1:8717
TOKEN="$(<~/.config/vibedeckd/token)"

curl -X PUT "$API/api/v1/plugins/stocks/credential" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  --data '{"apiKey":"YOUR_FINNHUB_KEY"}'
```

## Bind a stock control

Create a `Markets` page in the web configurator, select a key, dial, or touch
strip, and choose **Stock Watchlist**. Enter its ticker and refresh interval.
The control is now one plugin instance; the plugin receives its complete input
lifecycle. A press, dial push, or short touch triggers an immediate refresh.

`refreshSeconds` has a 30-second minimum to avoid provider abuse; start with
60 seconds. The equivalent raw binding is:

```bash
{
  "page": "markets",
  "control": "key",
  "index": 0,
  "plugin": "vibedeck.stock-watchlist",
  "settings": {"ticker": "AAPL", "refreshSeconds": 60}
}
```

The adapter applies the feedback only while the named page is active. Positive
changes are green, negative changes are red, unchanged quotes are neutral, and
unavailable data is amber. The plugin is display-only in this iteration and is
not investment advice.

## API

- `GET /api/v1/plugins/stocks` returns whether the Finnhub credential is
  present, but never returns the credential.
- `PUT /api/v1/plugins/stocks/credential` stores or clears the Finnhub key with
  `{ "apiKey": "..." }`.

Alpha Vantage will be a second provider adapter behind the same configuration
shape; it will require its own provider-specific credential field.
