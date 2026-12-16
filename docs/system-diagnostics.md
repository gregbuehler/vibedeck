# System Diagnostics capture

**vibedeck.diagnostics** is a trusted, daemon-provided plugin for capturing
evidence when the machine is still responding to Stream Deck+ controls but SSH
is unavailable.

Assign it to a key from the Deck workspace. Pressing the key writes a ZIP archive
under:

~~~text
~/.local/state/vibedeckd/diagnostics/
~~~

The archive includes the last 14 days of available journal entries, boot history,
kernel messages, SSH and NetworkManager logs, VibeDeck service logs, service
status, process and resource snapshots, network addresses/routes/listening
sockets, and core dump metadata. Individual commands have a 12 second timeout;
their output is capped, and failures are kept in the archive so missing
permissions or stalled services are visible.

The archive is stored with user-only permissions and is not uploaded anywhere.
Journal output can contain sensitive information, so keep the archive private.
When the VibeDeck web UI is reachable, open **Extensions → System Diagnostics**
to download the latest report. The download uses the same bearer-token
authentication as the rest of the VibeDeck API.

This button runs inside **vibedeckd**. It can capture the machine only while the
VibeDeck daemon and Stream Deck adapter are still processing events. It cannot
record state after the kernel, daemon, or adapter has stopped responding.
