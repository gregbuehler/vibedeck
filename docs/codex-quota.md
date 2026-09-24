# Codex Quota

The built-in `vibedeck.codex-quota` plugin shows the current Codex quota on a
key, dial, or touch strip. It displays the most constrained active quota window,
its reset countdown, and the average percentage consumed per day since that
window began. If Codex reports both short and weekly windows, the fallback label
includes both percentages.

VibeDeck queries the documented Codex app-server `account/rateLimits/read`
method over local stdio. The Codex process reads its own login; VibeDeck does not
read, copy, return, or persist Codex credentials. See the
[Codex App Server documentation](https://developers.openai.com/codex/app-server#6-rate-limits-chatgpt).

## Requirements

- Run `vibedeckd` as the same OS user that is logged in to Codex.
- Keep `codex` on the service `PATH`, or set `VIBEDECK_CODEX_BIN` to the absolute
  Codex executable path. The daemon also checks `$HOME/.local/bin/codex`.
- Use ChatGPT-backed Codex authentication. API-key-only and Bedrock
  authentication do not expose ChatGPT quota windows.

The default refresh interval is 60 seconds and can be changed per control from
60 to 3600 seconds. Pressing the control refreshes it immediately.

The burn rate is an estimate: `used percent / elapsed time in the current quota
window`. It is not an OpenAI forecast and resets with the quota window.
