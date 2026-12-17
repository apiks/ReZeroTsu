# Patched copy of discordgo

Source: `github.com/bwmarrin/discordgo` at `v0.29.1-0.20260214123928-f43dd94faaac` (commit `f43dd94`), non-test `.go`
files of the root package only. `go.mod` points at this directory with a `replace` directive.

## Why

Upstream `Session.Open` holds the Session lock while it reads the gateway's answer to Identify or Resume and passes
that answer to `onEvent`. When the answer is Op 9 (Invalid Session) or Op 7 (Reconnect), `onEvent` calls
`CloseWithCode`, which takes the same lock, and the Session deadlocks. The shard never reconnects and its guilds see
the bot offline until the process restarts. Discord answers a Resume with Op 9 whenever the session has expired, so
this follows any outage longer than the resume window.

## Changes (all in `wsapi.go`, each marked "ReZeroTsu patch")

- `Open` returns `ErrWSHandshakeRefused` on Op 7 or Op 9 instead of handing the packet to `onEvent`. On a
  non-resumable Op 9 it clears the session so the next attempt identifies. `reconnect()` then retries after its backoff.
- `decodeEvent` is split out of `onEvent` so `Open` can look at a packet before acting on it.
- `Open` sets a 30-second read deadline on each handshake read, so a stalled connection cannot hold the lock for good.

`internal/bot/gateway_recovery_test.go` fails if the first change is lost.

## Updating

Copy the new upstream files over this directory, re-apply the changes above, and run `scripts/check.sh`. Drop this
directory and the `replace` directive once upstream fixes the deadlock.
