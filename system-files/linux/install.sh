#!/bin/sh
name="raigeki"
target="linux-x64"

# create group and user
if ! getent group "${name}" >/dev/null 2>&1; then
	echo "Creating group: ${name}"
	addgroup --system "${name}"
fi
if ! id -u "${name}" >/dev/null 2>&1; then
	echo "Creating user: ${name}"
	adduser --system --no-create-home --disabled-login --home /nonexistent --shell /usr/sbin/nologin --ingroup "${name}" "${name}"
fi

# data directory, the unprivileged service user cannot create it itself
install -d -o "${name}" -g "${name}" -m 750 /var/db/${name}

# bin
install -v -m755 bin/${name} /usr/local/bin/${name}

# rc
if [ -d /lib/systemd/system/ ]; then
	install -v -m644 files/systemd/${name}.service /lib/systemd/system/
	systemctl daemon-reload
	# configuration for EnvironmentFile=, installed once and never overwritten
	if [ ! -e /etc/default/${name} ]; then
		install -v -o root -g root -m 640 env.example /etc/default/${name}
	fi
elif [ -d /etc/init.d/ ]; then
	install -v -m644 files/init.d/${name} /etc/init.d/
fi

# log rotation
install -v -m644 files/logrotate.d/${name} /etc/logrotate.d/
