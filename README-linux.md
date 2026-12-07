## Linux

### Installation script

Run `install.sh` to:

* create a user and group
* install the init script
* install the needed sudoers config file
* install the log rotation config file

### Firewall

The `nftables` service must be installed and running. Example for Debian:

```txt
apt install nftables
systemctl enable nftables
systemctl start nftables
mkdir -p /etc/nftables.d/
```

Here is the example ruleset that is needed for raigeki. Save as `/etc/nftables.d/raigeki.nft`:

```conf
TO BE UPDATED.
```

### Service

Enable and start the service:

```txt
systemctl enable raigeki.service
systemctl start raigeki.service
systemctl status raigeki.service
```
