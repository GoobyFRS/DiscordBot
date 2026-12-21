# DiscordBot
Personal Discord Bot built in Golang

| Command | Reply |
|---|---|
| `g!ping` | `pong!` |
| `g!weather <zip>` | City, current temp, conditions, today's high/low |
| `g!dig <domain>` | A records for a domain, like `dig +short` |
| `g!whois <domain>` | Registrar and key dates from WHOIS |
| `g!stock <ticker>` | Latest price, change and day range for a US stock or ETF |

Weather uses [Zippopotam.us](https://zippopotam.us) and [Open-Meteo](https://open-meteo.com). No API keys needed.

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
Update: `git pull && go build -o discordbot . && sudo systemctl restart discordbot`

Logs: `journalctl -u discordbot -f`

## Add a command
Add an entry to the `commands` map in `main.go`.
