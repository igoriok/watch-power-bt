# watch-power-bt

Reads power devices and serves their values to Prometheus, or prints them once:

- **JK BMS** over Bluetooth LE (`jk-bms-bt`). The BMS sends its records on its own, they are streamed as they arrive.
- **Deye inverter** through its Solarman Wi-Fi data logger (`solarman`), over TCP port 8899.
- **Inverter** over Bluetooth LE (`inverter`).

Bluetooth devices need BlueZ (`bluetoothd`) on Linux. The Solarman devices need only the network.

## Build

```
go build -o watch-power-bt .
go test ./...
```

## Commands

```
watch-power-bt prom  [--listen :9100] [--stale-after 1m]
watch-power-bt print [device]
```

- `prom` streams every device of the configuration in the background and serves the latest values on `/metrics`. The
  name of a metric starts with the type of its device, like `jk_bms_bt_battery_voltage`, and the label `device` is the
  name of the device. `<type>_up` is 1 while the device sends values and 0 when it sent none for `--stale-after`.
- `print` reads the device with the given name once, or every device when no name is given, and prints `key: value`
  lines.

Flags of every command:

| Flag | Meaning |
|---|---|
| `-c`, `--config` | Configuration file. Default: `./watch-power.yml`, then `~/.config/watch-power.yml`. |
| `--log-level` | `debug`, `info`, `warn` or `error`. Default: `log.level` of the configuration, then `info`. Debug also logs what the devices are doing. |
| `--log-file` | File that the log is also written to, besides stderr. It is appended to and never rotated. Default: `log.file` of the configuration. |

## Configuration

A YAML file. A value that is not set uses the default of the device.

```yaml
log:
  level: info                       # debug, info, warn or error
  file: /var/log/watch-power.log    # also write the log to this file

devices:
  battery:
    type: jk-bms-bt
    mac: aa:bb:cc:dd:ee:ff
    proto: jk02_32s                 # jk02_24s (up to 24 cells) or jk02_32s (up to 32 cells)

  inverter:
    type: solarman
    address: 192.168.1.24           # host name or IP address of the data logger
    serial: 2612749371              # serial number of the data logger, printed on it
    model: deye-sg03lp1             # add -bms to read the battery management system too
```

The name of a device (`battery`, `inverter`) is the value of the label `device`, and the prefix of its keys in `print`.

### `jk-bms-bt`

| Key | Default | Meaning |
|---|---|---|
| `mac` | | Bluetooth address of the BMS. |
| `proto` | | `jk02_24s` or `jk02_32s`, the layout of the cell data record. |
| `info_timeout` | `5s` | How long to wait for the device info. |
| `cell_data_timeout` | `30s` | How long the BMS may send no cell data, before the connection is dropped and made again. |
| `services_timeout` | `10s` | How long to wait for the Bluetooth services. |
| `discovery_timeout` | `30s` | How long to look for the BMS. |
| `connect_attempts` | `3` | How many times to try to connect. |

To find the address of a BMS, run `scripts/find-jk-bms.sh`. Disconnect the phone app first, the BMS talks to one
client at a time.

The device info of a BMS includes its passcodes (`device_passcode`, `passcode`, `setup_passcode`). They are
credentials that anyone in Bluetooth range can read, and they are served like any other value. Do not expose
`/metrics` to a network you do not trust.

### `solarman`

| Key | Default | Meaning |
|---|---|---|
| `address` | | Host name or IP address of the data logger. |
| `serial` | | Serial number of the data logger, not the one of the inverter. |
| `model` | | Required. `deye-sg01lp1`, `deye-sg02lp1`, `deye-sg03lp1` or `deye-sg05lp1`. With the suffix `-bms`, like `deye-sg03lp1-bms`, the data of the battery management system is read too, which only an inverter with a battery that talks to it has. |
| `port` | `8899` | TCP port of the data logger. |
| `slave_id` | `1` | Modbus slave id of the inverter. |
| `max_registers` | `100` | Most registers in one request, at most 125. Some inverters time out on large requests, the SG03LP1 on more than 16. |
| `timeout` | `10s` | How long to wait for the connection and for every answer. |
| `interval` | `1m` | How often the inverter is read. The registers that change slowly are read less often: the energy counters and the temperatures every 30 seconds, the battery management system every minute. |

### `inverter`

| Key | Default | Meaning |
|---|---|---|
| `mac` | | Bluetooth address of the inverter. |
| `interval` | `10s` | How often the inverter is read. |

The `output.mqtt` section is read from the file, but no command uses it yet.

## Docker

The image is built from the `Dockerfile`, for linux/amd64, arm64 and arm/v6.

```
docker build -t watch-power-bt .
```

Run it with the configuration mounted, and with the D-Bus socket of the host if a device uses Bluetooth. The host runs
`bluetoothd`, the image does not bundle BlueZ.

```
docker run -d --name watch-power-bt --restart unless-stopped \
  -p 9100:9100 \
  --security-opt apparmor=unconfined \
  -v /var/run/dbus:/var/run/dbus \
  -v "$(pwd)/watch-power.yml:/etc/watch-power/watch-power.yml:ro" \
  watch-power-bt
```

With Docker Compose, `compose.yaml` does the same. Put `watch-power.yml` next to it and start it:

```
docker compose up -d
```

It pulls `ghcr.io/igoriok/watch-power-bt:latest`. To build the image from the checkout instead, use
`docker compose up -d --build`. A setup that only reads Solarman data loggers can delete the D-Bus volume and the
`security_opt` lines.

The default command is `prom --config /etc/watch-power/watch-power.yml`. To print the values once:

```
docker run --rm \
  --security-opt apparmor=unconfined \
  -v /var/run/dbus:/var/run/dbus \
  -v "$(pwd)/watch-power.yml:/etc/watch-power/watch-power.yml:ro" \
  watch-power-bt print --config /etc/watch-power/watch-power.yml
```

`--security-opt apparmor=unconfined` is needed on hosts that use AppArmor (Ubuntu, Debian). The default profile of Docker
denies D-Bus, and the log then says `enable the Bluetooth adapter: An AppArmor policy prevents this sender from sending
this message`. Setups that do not use Bluetooth do not need it. In Docker Compose it is
`security_opt: ["apparmor:unconfined"]`.

The image runs as root. BlueZ only lets root and the users of the host's `bluetooth` group talk to it over D-Bus, and a
user of the image does not exist on the host, so it would be refused. A setup that only reads Solarman data loggers
needs no Bluetooth and no D-Bus mount, and can run as another user with `--user 65532`.
