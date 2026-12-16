#!/usr/bin/env python3
"""Translate Stream Deck+ HID events into vibedeckd API events.

This process owns the USB device. It intentionally has no configuration logic:
the daemon remains the single source of truth for bindings and actions.
"""

import argparse
import json
import logging
import signal
import threading
import time
import urllib.error
import urllib.request

from StreamDeck.DeviceManager import DeviceManager
from StreamDeck.Devices.StreamDeck import DialEventType, TouchscreenEventType
from StreamDeck.ImageHelpers import PILHelper
from PIL import ImageDraw, ImageFont


running = True


def stop(_signal, _frame):
    global running
    running = False


def post_event(api, token, control, index, event, data=None):
    request = urllib.request.Request(
        f"{api}/api/v1/events",
        data=json.dumps({"control": control, "index": index, "event": event, "data": data or {}}).encode(),
        headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json"},
        method="POST",
    )
    try:
        with urllib.request.urlopen(request, timeout=3) as response:
            if response.status != 202:
                logging.warning("event rejected: HTTP %s", response.status)
    except urllib.error.URLError as error:
        logging.warning("unable to deliver event: %s", error)


def get_config(api, token):
    request = urllib.request.Request(f"{api}/api/v1/config", headers={"Authorization": f"Bearer {token}"})
    with urllib.request.urlopen(request, timeout=3) as response:
        return json.load(response)


def get_feedback(api, token):
    request = urllib.request.Request(f"{api}/api/v1/feedback", headers={"Authorization": f"Bearer {token}"})
    with urllib.request.urlopen(request, timeout=3) as response:
        return {f"{item.get('page', '')}:{item['control']}:{item['index']}": item for item in json.load(response)}


def render(deck, config, feedback):
    active_page = config.get("activePage", "home")
    bindings = [binding for binding in config.get("bindings", []) if binding.get("page", active_page) == active_page]
    def feedback_for(control, index):
        return feedback.get(f"{active_page}:{control}:{index}", feedback.get(f":{control}:{index}", {}))
    deck.set_brightness(config.get("brightness", 65))
    def font_for(binding, fallback=18, bold=False):
        try:
            face = "/usr/share/fonts/open-sans/OpenSans-Bold.ttf" if bold else "/usr/share/fonts/open-sans/OpenSans-Regular.ttf"
            return ImageFont.truetype(face, binding.get("fontSize", fallback))
        except OSError:
            return ImageFont.load_default()

    def draw_stock(draw, display):
        title = display.get("title", "")
        primary = display.get("primary", "")
        secondary = display.get("secondary", "")
        tertiary = display.get("tertiary", "")
        trend = display.get("trend", "flat")
        trend_color = {"up": "#6ce09b", "down": "#ff8994"}.get(trend, "#aab6c7")
        draw.text((8, 8), title, font=font_for({}, 17, True), fill="#edf4ff", anchor="la")
        # Draw direction with pixels instead of a Unicode glyph: embedded font
        # coverage varies between minimal headless Linux installs.
        if trend == "up":
            draw.polygon([(105, 14), (112, 5), (119, 14)], fill=trend_color)
        elif trend == "down":
            draw.polygon([(105, 5), (112, 14), (119, 5)], fill=trend_color)
        else:
            draw.line([(106, 10), (118, 10)], fill=trend_color, width=2)
        price_font = font_for({}, 35, True)
        # Keep long quotes legible without making the common case smaller.
        if len(primary) > 8:
            price_font = font_for({}, 28, True)
        draw.text((60, 49), primary, font=price_font, fill="white", anchor="mm")
        draw.text((8, 76), secondary, font=font_for({}, 17, True), fill=trend_color, anchor="la")
        if tertiary:
            tertiary_color = {"up": "#6ce09b", "down": "#ff8994"}.get(display.get("tertiaryTrend", "flat"), "#aab6c7")
            draw.text((8, 94), tertiary, font=font_for({}, 13, True), fill=tertiary_color, anchor="la")
        values = display.get("sparkline", [])
        if len(values) > 1:
            low, high = min(values), max(values)
            span = high - low or 1
            spark_bottom, spark_height = (112, 6) if tertiary else (110, 17)
            points = []
            for i, value in enumerate(values):
                x = 8 + i * 104 / (len(values) - 1)
                y = spark_bottom - (value - low) * spark_height / span
                points.append((x, y))
            draw.line(points, fill=trend_color, width=2, joint="curve")

    def draw_quota(draw, display):
        title = display.get("title", "CODEX")
        primary = display.get("primary", "--")
        secondary = display.get("secondary", "QUOTA")
        tertiary = display.get("tertiary", "")
        progress = max(0, min(100, int(display.get("progress", 0))))
        trend = display.get("trend", "flat")
        accent = {"up": "#6ce09b", "down": "#ff8994"}.get(trend, "#f0bd68")
        draw.text((8, 8), title, font=font_for({}, 16, True), fill="#edf4ff", anchor="la")
        draw.text((60, 45), primary, font=font_for({}, 34, True), fill="white", anchor="mm")
        draw.text((60, 67), secondary, font=font_for({}, 12, True), fill=accent, anchor="mm")
        draw.rounded_rectangle((8, 78, 112, 88), radius=4, fill="#111820")
        if progress:
            draw.rounded_rectangle((8, 78, 8 + int(104 * progress / 100), 88), radius=4, fill=accent)
        if tertiary:
            footer = tertiary.split(" · ")
            draw.text((60, 98), footer[0], font=font_for({}, 9), fill="#c7d1de", anchor="mm")
            if len(footer) > 1:
                draw.text((60, 110), " · ".join(footer[1:]), font=font_for({}, 9), fill="#c7d1de", anchor="mm")

    def draw_weather_glyph(draw, glyph, cx, cy, background):
        sun = "#ffd166"
        cloud = "#d9e4f0"
        rain = "#70c7ff"

        def draw_sun(x, y, radius=6):
            for dx, dy in ((0, -1), (1, -1), (1, 0), (1, 1), (0, 1), (-1, 1), (-1, 0), (-1, -1)):
                draw.line((x + dx * 10, y + dy * 10, x + dx * (radius + 2), y + dy * (radius + 2)), fill=sun, width=2)
            draw.ellipse((x - radius, y - radius, x + radius, y + radius), fill=sun)

        def draw_cloud(x, y):
            draw.ellipse((x - 11, y - 2, x + 1, y + 10), fill=cloud)
            draw.ellipse((x - 5, y - 9, x + 8, y + 9), fill=cloud)
            draw.ellipse((x + 2, y - 3, x + 12, y + 8), fill=cloud)
            draw.rounded_rectangle((x - 10, y + 2, x + 11, y + 10), radius=4, fill=cloud)

        if glyph == "sun":
            draw_sun(cx, cy)
        elif glyph == "moon":
            draw.ellipse((cx - 9, cy - 9, cx + 9, cy + 9), fill=sun)
            draw.ellipse((cx - 2, cy - 12, cx + 12, cy + 2), fill=background)
        elif glyph == "partly-cloudy":
            draw_sun(cx - 4, cy - 4, 5)
            draw_cloud(cx + 3, cy + 2)
        elif glyph == "cloud":
            draw_cloud(cx, cy)
        elif glyph == "fog":
            for offset in (-5, 1, 7):
                draw.line((cx - 12, cy + offset, cx + 12, cy + offset), fill=cloud, width=2)
        elif glyph in ("rain", "snow", "storm"):
            draw_cloud(cx, cy - 2)
            if glyph == "rain":
                for offset in (-7, 0, 7):
                    draw.line((cx + offset, cy + 11, cx + offset - 2, cy + 16), fill=rain, width=2)
            elif glyph == "snow":
                for offset in (-7, 0, 7):
                    y = cy + 13
                    draw.line((cx + offset - 2, y, cx + offset + 2, y), fill=rain, width=2)
                    draw.line((cx + offset, y - 2, cx + offset, y + 2), fill=rain, width=2)
            else:
                draw.polygon(((cx - 2, cy + 9), (cx + 3, cy + 9), (cx, cy + 14), (cx + 4, cy + 14), (cx - 3, cy + 21), (cx - 1, cy + 15), (cx - 5, cy + 15)), fill=sun)

    def draw_weather(draw, display, x0, center, background):
        mode = display.get("mode", "now")
        title = display.get("title", "WEATHER")
        title_size = 10 if len(title) > 18 else 13
        draw.text((x0 + 12, 11), title, font=font_for({}, title_size, True), fill="#a9bad0", anchor="la")
        mode_label = {"now": "NOW", "today": "TODAY · °F", "hourly": "NEXT 6H · °F"}.get(mode, "NOW")
        draw.text((x0 + 188, 11), mode_label, font=font_for({}, 9, True), fill="#a9bad0", anchor="ra")

        if mode == "today":
            draw_weather_glyph(draw, display.get("icon", ""), x0 + 40, 48, background)
            primary = display.get("primary", "-- / --")
            draw.text((center + 18, 45), primary, font=font_for({}, 22, True), fill="white", anchor="mm")
            draw.text((center, 68), display.get("secondary", ""), font=font_for({}, 11, True), fill="#edf4ff", anchor="mm")
            if display.get("tertiary"):
                draw.text((center, 89), display["tertiary"], font=font_for({}, 9), fill="#c7d1de", anchor="mm")
            return

        if mode == "hourly":
            values = display.get("sparkline", [])
            labels = display.get("chartLabels", [])
            if len(values) > 1:
                low, high = min(values), max(values)
                span = high - low or 1
                left, right = x0 + 21, x0 + 179
                top, bottom = 34, 66
                points = []
                for i, value in enumerate(values):
                    x = left + i * (right - left) / (len(values) - 1)
                    y = bottom - (value - low) * (bottom - top) / span
                    points.append((x, y))
                draw.line(points, fill="#70c7ff", width=2, joint="curve")
                for i, (x, y) in enumerate(points):
                    draw.ellipse((x - 2, y - 2, x + 2, y + 2), fill="#d9f2ff")
                    draw.text((x, max(27, y - 8)), f"{values[i]:.0f}°", font=font_for({}, 8, True), fill="white", anchor="mm")
                    label = labels[i] if i < len(labels) else ""
                    draw.text((x, 76), label, font=font_for({}, 8), fill="#c7d1de", anchor="mm")
            else:
                draw.text((center, 53), display.get("secondary", "Hourly data unavailable"), font=font_for({}, 12), fill="#c7d1de", anchor="mm")
            if display.get("tertiary"):
                draw.text((center, 91), display["tertiary"], font=font_for({}, 10), fill="#c7d1de", anchor="mm")
            return

        draw_weather_glyph(draw, display.get("icon", ""), x0 + 40, 41, background)
        primary = display.get("primary", "--")
        primary_font = font_for({}, 32 if len(primary) < 6 else 26, True)
        draw.text((center + 18, 43), primary, font=primary_font, fill="white", anchor="mm")
        draw.text((center, 67), display.get("secondary", ""), font=font_for({}, 14, True), fill="#edf4ff", anchor="mm")
        if display.get("tertiary"):
            draw.text((center, 88), display["tertiary"], font=font_for({}, 10), fill="#c7d1de", anchor="mm")
    for index in range(deck.key_count()):
        binding = next((b for b in bindings if b.get("control") == "key" and b.get("index") == index), None)
        binding = {**(binding or {}), **feedback_for("key", index)}; image = PILHelper.create_key_image(deck, background=binding.get("color", "#151a21"))
        draw = ImageDraw.Draw(image)
        if binding.get("display", {}).get("kind") in ("stock", "insider-sentiment"):
            draw_stock(draw, binding["display"])
        elif binding.get("display", {}).get("kind") == "quota":
            draw_quota(draw, binding["display"])
        else:
            label = binding.get("label", "")
            if label:
                align = binding.get("textAlign", "center"); x = {"left": 8, "center": 60, "right": 112}.get(align, 60)
                draw.multiline_text((x, 60), label, font=font_for(binding), fill="white", anchor={"left":"lm","center":"mm","right":"rm"}.get(align,"mm"), align=align, spacing=2)
        deck.set_key_image(index, PILHelper.to_native_key_format(deck, image))
    touch_feedback = feedback_for("touchscreen", 0)
    image = PILHelper.create_touchscreen_image(deck, background=touch_feedback.get("color", "#10151d"))
    draw = ImageDraw.Draw(image)
    for index in range(4):
        binding = next((b for b in bindings if b.get("control") == "dial" and b.get("index") == index), None)
        binding = {**(binding or {}), **feedback_for("dial", index)}; x0 = index * 200; draw.rectangle((x0 + 2, 2, x0 + 198, 98), fill=binding.get("color", "#1d2632"))
        x = index * 200 + 100
        display = binding.get("display", {})
        if display.get("kind") == "clock":
            clock_text = display.get("primary", "--:--:--")
            clock_font = font_for({}, 26 if len(clock_text) > 9 else 30, True)
            draw.text((x0 + 12, 13), display.get("title", ""), font=font_for({}, 14, True), fill="#a9bad0", anchor="la")
            draw.text((x, 50), clock_text, font=clock_font, fill="white", anchor="mm")
            draw.text((x, 83), display.get("secondary", ""), font=font_for({}, 14), fill="#c8d2df", anchor="mm")
        elif display.get("kind") == "weather":
            draw_weather(draw, display, x0, x, binding.get("color", "#1d2632"))
        else:
            label = binding.get("value") or binding.get("label", f"Dial {index + 1}")
            draw.multiline_text((x, 50), label, font=font_for(binding, 20), fill="white", anchor="mm", align="center", spacing=2)
    if touch_feedback.get("label"):
        draw.multiline_text((400, 10), touch_feedback["label"], font=font_for(touch_feedback, 16), fill="white", anchor="ma", align="center")
    deck.set_touchscreen_image(
        PILHelper.to_native_touchscreen_format(deck, image),
        width=deck.TOUCHSCREEN_PIXEL_WIDTH,
        height=deck.TOUCHSCREEN_PIXEL_HEIGHT,
    )


def flash_key(deck, index):
    image = PILHelper.create_key_image(deck, background="#2fbd72")
    draw = ImageDraw.Draw(image)
    draw.text((60, 60), "OK", font=ImageFont.load_default(), fill="white", anchor="mm")
    deck.set_key_image(index, PILHelper.to_native_key_format(deck, image))


def draw_navigation_spinner(deck, index, frame):
    image = PILHelper.create_key_image(deck, background="#18212d")
    draw = ImageDraw.Draw(image)
    start = (frame * 32) % 360
    draw.arc((29, 29, 91, 91), start=start, end=start + 250, fill="#65bdf5", width=8)
    deck.set_key_image(index, PILHelper.to_native_key_format(deck, image))


def navigation_binding(config, index):
    active_page = config.get("activePage", "home")
    return next((binding for binding in config.get("bindings", [])
                 if binding.get("page", active_page) == active_page
                 and binding.get("control") == "key" and binding.get("index") == index
                 and binding.get("plugin") == "vibedeck.navigate"), None)


def await_navigation(deck, api, token, index, previous_page):
    deadline = time.monotonic() + 3
    frame = 0
    while running and deck.is_open() and time.monotonic() < deadline:
        try:
            config = get_config(api, token)
            if config.get("activePage") != previous_page:
                render(deck, config, get_feedback(api, token))
                return
        except urllib.error.URLError:
            pass
        draw_navigation_spinner(deck, index, frame)
        frame += 1
        time.sleep(.08)
    try:
        render(deck, get_config(api, token), get_feedback(api, token))
    except urllib.error.URLError:
        pass


def connect(api, token):
    decks = DeviceManager().enumerate()
    deck = next((item for item in decks if item.deck_type() == "Stream Deck +"), None)
    if deck is None:
        return None

    deck.open()
    logging.info("connected to %s (%s)", deck.deck_type(), deck.id())
    key_pressed, key_holds = {}, {}

    def on_key(_deck, index, pressed):
        if pressed:
            key_pressed[index] = True
            try:
                config = get_config(api, token)
            except urllib.error.URLError:
                config = {}
            post_event(api, token, "key", index, "press", {"pressed": True})
            def send_hold():
                if key_pressed.get(index):
                    post_event(api, token, "key", index, "hold", {"heldMs": 750})
            key_holds[index] = threading.Timer(.75, send_hold)
            key_holds[index].daemon = True
            key_holds[index].start()
            if navigation_binding(config, index):
                threading.Thread(target=await_navigation, args=(deck, api, token, index, config.get("activePage")), daemon=True).start()
            else:
                flash_key(deck, index)
        else:
            key_pressed[index] = False
            if index in key_holds:
                key_holds[index].cancel()
            post_event(api, token, "key", index, "release", {"pressed": False})

    def on_dial(_deck, index, event_type, value):
        if event_type == DialEventType.TURN and value:
            post_event(api, token, "dial", index, "turn", {"delta": value, "pressed": bool(_deck.last_dial_states[index])})
        elif event_type == DialEventType.PUSH and value:
            post_event(api, token, "dial", index, "push", {"pressed": True})

    def on_touch(_deck, event_type, _value):
        event = {
            TouchscreenEventType.SHORT: "short",
            TouchscreenEventType.LONG: "long",
            TouchscreenEventType.DRAG: "drag",
        }.get(event_type)
        if event:
            post_event(api, token, "touchscreen", 0, event, _value)

    deck.set_key_callback(on_key)
    deck.set_dial_callback(on_dial)
    deck.set_touchscreen_callback(on_touch)

    render(deck, get_config(api, token), get_feedback(api, token))
    return deck


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--api", default="http://127.0.0.1:8717")
    parser.add_argument("--token-file", required=True)
    args = parser.parse_args()
    token = open(args.token_file, encoding="utf-8").read().strip()

    signal.signal(signal.SIGINT, stop)
    signal.signal(signal.SIGTERM, stop)
    while running:
        deck = None
        try:
            deck = connect(args.api.rstrip("/"), token)
            if deck is None:
                logging.info("Stream Deck+ not found; retrying")
            last_render = time.monotonic()
            while running and deck is not None and deck.is_open():
                if time.monotonic() - last_render >= 1:
                    render(deck, get_config(args.api.rstrip("/"), token), get_feedback(args.api.rstrip("/"), token))
                    last_render = time.monotonic()
                time.sleep(.2)
        except Exception:
            logging.exception("Stream Deck+ adapter failed; retrying")
        finally:
            if deck is not None:
                deck.close()
        if running:
            time.sleep(3)


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
    main()
