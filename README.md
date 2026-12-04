# Voicemail Detector for Asterisk

Replace `AMD()` with [Voicemail Detector](https://voicemaildetector.com) by changing one line of
the dialplan. The connector tells whether a person or a machine answered and sets the same
variables `AMD()` sets, so Vicidial and anything else that reads `AMDSTATUS` keeps working.

```diff
-exten => 8369,n,AMD(2000,2000,1000,5000,120,50,4,256)
+exten => 8369,n,EAGI(voicemaildetector,2000,2000,1000,5000,120,50,4,256)
```

It works with every Asterisk from 11 to 24, including the builds Vicidial ships, on Linux
(amd64 or arm64) with kernel 3.2 or later: CentOS 7, Debian 8, Ubuntu 14.04 and anything newer.

## Install

You need an API key from the [dashboard](https://voicemaildetector.com/dashboard).

```sh
curl -fsSL https://voicemaildetector.com/install.sh | sudo sh
sudo voicemaildetector setup
```

`setup` asks for the key, finds Asterisk, starts the service and sends a recorded voicemail
greeting through it to check that everything answers. Then change the dialplan yourself, or let
the connector do it:

```sh
sudo voicemaildetector enable    # every AMD(…) in extensions.conf becomes EAGI(voicemaildetector,…)
sudo voicemaildetector disable   # and back
```

Both show the change before making it, keep a copy of the previous file and reload the dialplan.

## What the dialplan gets

| Variable | Value |
|---|---|
| `VDSTATUS` | `HUMAN`, `MACHINE`, `NOTSURE` or `HANGUP` |
| `VDCAUSE` | The verdict and when it was given, like `MACHINE-1840`; `UNKNOWN-5000` when the audio did not tell; `ERROR-…` when there was no verdict |
| `VDMS` | Milliseconds of audio heard when the verdict was given |
| `AMDSTATUS`, `AMDCAUSE` | The same, where `AMD()` puts them |

The call waits at most the fourth `AMD()` parameter, `totalAnalysisTime` (5000 ms above), as it
did with `AMD()`, but never less than 3 seconds. With no parameters it waits at most 5 seconds.

### When there is no verdict

If the service is down, the API cannot be reached, the account has no calls left or the plan is
at its limit of simultaneous calls, the connector answers at once with the status set by
`on_error` in `/etc/voicemaildetector/config` (`NOTSURE` unless you change it) and a cause that
says why:

| `VDCAUSE` | Meaning |
|---|---|
| `ERROR-NOSERVICE` | The local service is not running |
| `ERROR-UNAVAILABLE` | The API could not be reached |
| `ERROR-KEY` | The API key was refused |
| `ERROR-PAYMENT` | The account has no calls left |
| `ERROR-TOOMANYCALLS` | The plan is at its limit of simultaneous calls |
| `ERROR-BUSY` | The API is busy; the next call will likely go through |
| `ERROR-TIMEOUT` | No verdict in time |

To choose your own fallback, branch on the cause:

```
exten => 8369,n,EAGI(voicemaildetector,2000,2000,1000,5000,120,50,4,256)
exten => 8369,n,GotoIf($["${VDCAUSE:0:6}" = "ERROR-"]?fallback)
```

## How it works

```
Asterisk ──EAGI──▶ voicemaildetector (one short process per call)
                        │ audio over a local socket
                        ▼
                   voicemaildetector serve (one service) ══gRPC/TLS══▶ api.voicemaildetector.com
```

The service holds the API key and a few long-lived encrypted connections that all calls share,
so a call does not open a connection of its own and the key never appears in the dialplan. Audio
goes as G.711 µ-law, 64 kbit/s per call. The per-call process only moves audio between Asterisk
and the service.

## Commands

| Command | Does |
|---|---|
| `voicemaildetector setup` | Writes the settings, installs the service and checks it |
| `voicemaildetector test [file.wav]` | Sends a recording through the service and prints the verdict |
| `voicemaildetector doctor` | Checks Asterisk, the service, the API and the dialplan |
| `voicemaildetector status` | Shows the connections to the API and call counts |
| `voicemaildetector enable` / `disable` | Switches `extensions.conf` between `AMD()` and the connector |

## Settings

`/etc/voicemaildetector/config`, one `name = value` per line; `VOICEMAILDETECTOR_<NAME>`
environment variables override it.

| Name | Default | |
|---|---|---|
| `key` | | API key, `vd_…` |
| `on_error` | `NOTSURE` | Status when there is no verdict: `NOTSURE`, `HUMAN` or `MACHINE` |
| `decision_timeout_ms` | `5000` | Longest wait when the dialplan gives no `AMD()` parameters, 3000 to 30000 |
| `api` | `api.voicemaildetector.com:443` | |
| `connections` | `2` | Connections to the API that calls are spread over |
| `socket` | `/run/voicemaildetector/agi.sock` | |
| `socket_group` | `asterisk` | Group allowed to use the socket when systemd does not create it |

## Testing

`lab/` builds every supported Asterisk in Docker and runs the same calls through each: a
greeting, a short hello, silence and a caller who hangs up during detection.

```sh
lab/asterisk/build.sh                     # one image per line of lab/asterisk/versions.txt
go run ./lab/fakeapi &                    # a stand-in for the API that decides on loudness
voicemaildetector serve -config <config>  # with api = http://127.0.0.1:29191, key = vd_test
lab/matrix.sh <binary> <socket-dir> lab/demo <out-dir>
```

CI runs this for all 18 builds on every change.

## Security

Report vulnerabilities to contact@voicemaildetector.com. See [SECURITY.md](SECURITY.md).

## License

Apache 2.0.
