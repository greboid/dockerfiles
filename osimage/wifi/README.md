# wifi

The osimage `minimal` image plus Intel AX210 WiFi support, built with apko and
published to `git.mouse-lake.ts.net/osimage/wifi`.

WiFi comes from the `osimage-wifi` package: AX210 firmware, `wireless-regdb`,
`iwd` (enabled) and a systemd-networkd DHCP config for WLAN interfaces. WLAN
links are not required for `network-online.target`.

## Connect to a network

```sh
iwctl station wlan0 connect <SSID>
```

iwd stores the credentials in `/var/lib/iwd` and reconnects on boot.
