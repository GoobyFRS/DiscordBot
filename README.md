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
| `g!email <domain>` | Whether the domain allows receiving and sending mail, has DMARC, and is on the Spamhaus spamlist |
| `g!sslcheck <domain>` | Letter grade (A, B, C, D, F) for the site's TLS certificate, with a short reason |
| `g!coinflip [n]` | `Heads (1)` or `Tails (0)`; with `n`, flips n times and shows a tally (n up to `max_coinflips`, default 10) |
| `g!roll <die> [n]` | Rolls a d4, d6, d8, d10, d12 or d20 n times (default 1, up to 100); shows each roll and the sum |
| `g!birdfact` | A random bird fact from `birdfacts.txt` |
| `g!ticketpanel` | Posts the **Open Ticket** button in the support channel (support staff only) |
| `g!help` | Lists all commands with their syntax and a link to this repo |
| `g!remind YYYY-MM-DD at HHMM <message>` | Pings you in the same channel at that time (24-hour clock) |

Weather uses [Zippopotam.us](https://zippopotam.us) and [Open-Meteo](https://open-meteo.com). No API keys needed.

Reminder times use the `timezone` from config (system zone if unset). Reminders are saved to `reminders.json` in the working directory, so they survive restarts; any that came due while the bot was down are sent when it starts. Each user can have up to `max_reminders_per_user` (default 10) pending.

Each user can run up to `user_commands_per_second` commands (default 2) in any one second; the bot ignores the rest without replying.

Stock prices come from Yahoo Finance's unofficial chart API, may be delayed, and need no API key. The API may change or block the bot without notice.

`g!email` queries the Spamhaus DBL over DNS. Spamhaus refuses queries from public resolvers such as 8.8.8.8 and 1.1.1.1; the spamlist then shows `Unknown`.

`g!sslcheck` grades: A = 30+ days left, B = 14-29, C = 7-13, D = under 7, F = expired, wrong domain or untrusted.

Bird facts live in `birdfacts.txt`, one per line; blank lines are ignored. They are built into the binary, so rebuild after editing.

## Announcements
The bot can post to one channel when something new comes out. Set `announcements.channel_id` in the config to turn it on. Posts never ping anyone.

- **GitHub:** the latest stable release of each repo in `github_repos`. Prereleases, drafts and bare tags are skipped. Repos that release each component separately, like MeshCore, get one post per version.
- **YouTube:** new full videos. Shorts and livestreams are skipped.
- **Minecraft Java Edition:** full releases, not snapshots.

No API keys needed. What has been announced is saved to `announcements.json` in the working directory. The first check of a new source only records what already exists, so old releases aren't posted.

## Tickets
Needs GoobyDesk v1.1.57 or newer.

Users can open helpdesk tickets from a button. Each ticket gets a private thread and is saved in [GoobyDesk](https://github.com/GoobyFRS/GoobyDesk). Set `tickets.channel_id` in the config to turn it on.

1. In GoobyDesk, create an account for the bot with the ITSM technician role, and create an API key on its profile page. Keys last at most 365 days, so plan to replace it. Don't use an admin's key.
2. In the support channel, give the bot `View Channel`, `Send Messages`, `Embed Links`, `Read Message History`, `Create Private Threads`, `Send Messages in Threads` and `Manage Threads`.
3. Let the bot mention the staff role, which adds staff to each thread: turn on "Allow anyone to @mention this role". Discord may not add everyone if the role is large, so also give staff `Manage Threads` in the channel; they can then see every ticket thread.
4. Fill in `tickets` in the config, including each technician's GoobyDesk username, and restart the bot.
5. As staff, run `g!ticketpanel`.

In the thread, staff can:

- **Claim** a ticket, which assigns it to them in GoobyDesk.
- **Close** a ticket, which copies the conversation to GoobyDesk as worknotes, closes it there, and locks the thread. Files are listed by name only.

The bot checks GoobyDesk every minute and posts status changes. When a ticket is closed there, the bot copies the conversation and locks the thread.

If GoobyDesk is down, the thread still opens and staff get a button to send the ticket again. Worknotes are never posted to Discord. GoobyDesk doesn't get the user's email address, so they only get updates in Discord.

Open tickets are saved to `tickets.json` in the working directory.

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

## License

DiscordBot is source-available under the [MIT License with the Commons Clause](LICENSE). You may use it to run your own bot, change it, and share it for free. You may not sell it, or charge others for hosting or supporting it.
