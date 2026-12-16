# Weather Locations

The built-in `vibedeck.weather` plugin is designed for a Stream Deck+ dial. Its
touchscreen segment shows a condition glyph, temperature, wind, and humidity.

Turn the dial to cycle through:

1. Beaverton, Oregon (`97008`)
2. Costa Mesa, California (`92626`)
3. Grenada, Mississippi (`38901`)

Costa Mesa includes multiple ZIP codes; `92626` is used as its representative
area. Press the dial to cycle through three views:

1. **Now:** current temperature, conditions, wind, and humidity
2. **Today:** high and low temperatures, precipitation chance, sunrise, and sunset
3. **Hourly:** a six-hour temperature trend and the highest precipitation chance

The plugin refreshes selected locations every 15 minutes and caches results
locally in memory. It uses Open-Meteo's public geocoding and forecast APIs, so
the VibeDeck host needs internet access. Temperatures and wind speeds are shown
in Fahrenheit and miles per hour.
The dial returns to Beaverton and the Now view after a daemon restart.
