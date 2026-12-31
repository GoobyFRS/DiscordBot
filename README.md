# DiscordBot
Personal Discord Bot built in Golang

| Command | Reply |
|---|---|
| `g!ping` | `pong!` |
| `g!weather <zip>` | City, current temp, conditions, today's high/low |
| `g!dig <domain>` | A records for a domain, like `dig +short` |
| `g!digv6 <domain>` | AAAA (IPv6) records for a domain |
| `g!whois <domain>` | Registrar and key dates from WHOIS |
| `g!stock <ticker>` | Latest price, change and day range for a US stock or ETF |
| `g!coinflip [n]` | `Heads (1)` or `Tails (0)`; with `n`, flips n times and shows a tally (n up to `max_coinflips`, default 10) |
| `g!help` | Lists all commands with their syntax and a link to this repo |
| `g!remind YYYY-MM-DD at HHMM <message>` | Pings you in the same channel at that time (24-hour clock) |

Weather uses [Zippopotam.us](https://zippopotam.us) and [Open-Meteo](https://open-meteo.com). No API keys needed.

Reminder times use the `timezone` from config (system zone if unset). Reminders are saved to `reminders.json` in the working directory, so they survive restarts; any that came due while the bot was down are sent when it starts. Each user can have up to `max_reminders_per_user` (default 10) pending.

Each user can run up to `user_commands_per_second` commands (default 2) in any one second; the bot ignores the rest without replying.

Stock prices come from Yahoo Finance's unofficial chart API, may be delayed, and need no API key. The API may change or block the bot without notice.

## Discord setup
1. Create an app at https://discord.com/developers/applications.
2. **Bot** tab: copy the token and enable **Message Content Intent**.
3. **OAuth2 > URL Generator**: scope `bot`, permissions `View Channels` and `Send Messages`. Open the URL to invite the bot.

## Config
```sh
cp config.example.yaml config.yaml
```
Set the token, command prefix, and allowed channels there. Restart the bot after changes.

## Run locally
```sh
go run .
```

## Install as service
Runs as `matt` from `/home/matt/GitHub/DiscordBot`.

```sh
cd /home/matt/GitHub/DiscordBot
cp config.example.yaml config.yaml   # then edit
go build -o discordbot .
sudo cp discordbot.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now discordbot
```
Update: `./easy-build.sh` pulls the latest code, builds it, restarts the service and checks that it stayed up. Run it without `sudo`.

Logs: `journalctl -u discordbot -f`

## Add a command
Add an entry to the `commands` map in `main.go`. Wrap handlers that only need their arguments in `argsOnly`; take a `cmdContext` to get the channel, author or timezone.
