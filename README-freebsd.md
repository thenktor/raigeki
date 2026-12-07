## FreeBSD

### Installation script

Run `install.sh` to:

* create a user and group
* install the init script
* install the needed sudoers config file
* install the log rotation config file

### Firewall

Here are some basic firewall rules that could be added to `/etc/pf.conf`:

```conf
##########
# macros #
##########

raigeki_port = 4110

#############
# filtering #
#############

# allow tcp connections to raigeki with rate limit
pass in proto tcp from any to port $raigeki_port \
	flags S/SA keep state \
	(max-src-conn-rate 15/30)
```


### Service

To change default settings of the service, see comments in the init script at `/usr/local/etc/rc.d/`. For example:

```txt
sysrc raigeki_password="here is a passphrase with spaces"
sysrc raigeki_port=10000
```

Enable and start the service:

```txt
service raigeki enable
service raigeki start
```

### Using a privileged port

The rc script by default starts raigeki as user called raigeki. If you want to use a privileged port (ports below 1024), then use `security/portacl-rc` like this:

```txt
pkg install security/portacl-rc
sysrc portacl_users+=raigeki
sysrc portacl_user_raigeki_tcp="80"
service portacl enable
service portacl start
```

If you do this inside a jail, it will fail. Instead do the config above on the jail host and add to the bastille `jail.conf`:

```txt
securelevel = 0;
```

Inside the jail add to `/etc/rc.conf` to restore the default securelevel after boot:

```txt
kern_securelevel_enable="YES"
kern_securelevel="2"
```
