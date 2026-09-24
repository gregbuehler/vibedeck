# World Clock

The built-in `vibedeck.world-clock` plugin is designed for a Stream Deck+ dial.
It shows the current time and date in the dial's touchscreen segment.

Turn the dial in either direction to cycle through:

1. Pacific time (`PST` or `PDT`, depending on daylight saving time)
2. Eastern time (`EST` or `EDT`)
3. Zulu (`UTC`)

The display refreshes every second. The selected zone remains active while
the daemon is running; restarting the daemon returns the dial to Pacific time.
