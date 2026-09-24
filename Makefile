.PHONY: build test adapter install-user-services

build:
	go build -o vibedeckd ./cmd/vibedeckd

test:
	go test ./...

adapter:
	uv venv --allow-existing .venv
	uv pip install --python .venv/bin/python -r requirements-adapter.txt

install-user-services: build adapter
	mkdir -p ~/.config/systemd/user
	install -m 0644 systemd/vibedeckd.service systemd/vibedeckd-hid.service ~/.config/systemd/user/
	systemctl --user daemon-reload
	systemctl --user enable --now vibedeckd.service vibedeckd-hid.service

install-udev-rule:
	sudo install -m 0644 systemd/90-vibedeckd.rules /etc/udev/rules.d/90-vibedeckd.rules
	sudo udevadm control --reload-rules
	sudo udevadm trigger --subsystem-match=usb
	sudo udevadm trigger --subsystem-match=hidraw
