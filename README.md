# DiscordBot
Personal Discord Bot built in Golang

| Command | Reply |
|---|---|
| `g!ping` | `pong!` |
| `g!weather <zip>` | City, current temp, conditions, today's high/low |

Weather uses [Zippopotam.us](https://zippopotam.us) and [Open-Meteo](https://open-meteo.com). No API keys needed.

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

## Deploy to Oracle Cloud (VM.Standard.E2.1.Micro)
Build on your own machine; the VM only has 1 GB RAM. No inbound ports are needed.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o discordbot .
scp discordbot config.yaml discordbot.service USER@VM_IP:/tmp/
```
`USER` is `opc` on Oracle Linux, `ubuntu` on Ubuntu.

On the VM:
```sh
sudo useradd --system --shell /sbin/nologin discordbot
sudo mkdir -p /opt/discordbot
sudo install -m 755 /tmp/discordbot /opt/discordbot/
sudo install -m 600 -o discordbot /tmp/config.yaml /opt/discordbot/
sudo install -m 644 /tmp/discordbot.service /etc/systemd/system/
sudo restorecon -R /opt/discordbot /etc/systemd/system/discordbot.service 2>/dev/null
rm /tmp/discordbot /tmp/config.yaml /tmp/discordbot.service
sudo systemctl daemon-reload
sudo systemctl enable --now discordbot
```
Logs: `journalctl -u discordbot -f`

## Deploy with GitHub Actions
The `nonprod-deploy` workflow builds, tests, installs, and restarts the bot. It never touches `config.yaml`.

1. Do the manual deploy above once, so the VM has the `discordbot` user and `config.yaml`.
2. Install a runner **on the VM** (repo **Settings > Actions > Runners**, Linux x64) with the extra label `nonprod`. Its user needs passwordless sudo.
3. Run it from **Actions > nonprod-deploy > Run workflow**.

This repo is public, so under **Settings > Actions > General** require approval for all external contributors. Otherwise a fork's pull request could run code on the VM.

## Add a command
Add an entry to the `commands` map in `main.go`.
