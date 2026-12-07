#!/bin/sh
name="raigeki"
target="freebsd-x64"

# create group and user
if ! getent group "${name}" >/dev/null 2>&1; then
	echo "Creating group: ${name}"
	pw groupadd "${name}"
fi
if ! id -u "${name}" >/dev/null 2>&1; then
	echo "Creating user: ${name}"
	pw useradd -c "${name} user" -d /nonexistent -s /usr/sbin/nologin -g "${name}" -n "${name}"
fi

# data directory, the unprivileged service user cannot create it itself
install -d -o "${name}" -g "${name}" -m 750 /var/db/${name}

# bin
install -v -m755 bin/${name} /usr/local/bin/${name}

# rc
mkdir -p /usr/local/etc/rc.d/
install -v -m755 files/rc.d/${name} /usr/local/etc/rc.d/

# log rotation
mkdir -p /usr/local/etc/newsyslog.conf.d/
install -v -m644 files/newsyslog.conf.d/${name}.conf /usr/local/etc/newsyslog.conf.d/

# configuration, installed once and never overwritten
if [ ! -e /usr/local/etc/${name}.env ]; then
	install -v -o root -g wheel -m 640 env.example /usr/local/etc/${name}.env
fi
