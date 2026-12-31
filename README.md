# wa

WhatsApp in the terminal: chats, groups, communities, channels, status, polls, voice messages, stickers and
pictures, with keys and mouse.

![A group chat with photos, a voice message, a file and an event, and the group info beside it](docs/chat.jpg)

*Everybody in these pictures is made up. `wa --demo` shows the same without an account.*

> **Before you link your account:** wa is not made by WhatsApp or connected to it. WhatsApp has no official way for
> programs like this, they are against its [terms](https://www.whatsapp.com/legal/terms-of-service), and accounts have
> been blocked for using them. That is rare for normal personal use, but it is your decision. Don't use wa for mass messages.

This is an early version. Everything is tested with a simulated account; not every feature has been tried with a real one yet.

## Install

You need [Go](https://go.dev) 1.26 or newer, and [ffmpeg](https://ffmpeg.org) for voice messages, videos and stickers.

```sh
brew install go ffmpeg
git clone https://github.com/JuxtaRYCT/wa && cd wa
make install        # puts wa and whatsapp into ~/.local/bin
```

It runs on macOS and Linux. Pictures need [Ghostty](https://ghostty.org) or [kitty](https://sw.kovidgoyal.net/kitty/), also inside
of tmux with `set -g allow-passthrough on`. Other terminals show them as colored blocks. The icons need a
[Nerd Font](https://www.nerdfonts.com).

## Start

Run `wa`. On your phone open **Settings, Linked devices, Link a device** and scan the code, or press `p` to link with
your number. Your phone then sends your chats, which can take a few minutes.

| | |
|---|---|
| `wa` or `whatsapp` | Open it |
| `wa ada` | Open it with a chat |
| `wa --demo` | Look around without an account |

## What it does

![A poll in a group, and a status](docs/more.jpg)

- **Messages:** bold, italic, code, quotes and lists, answers, private answers, mentions, reactions, edit, delete for you or everyone, forward, star, pin, keep, labels, link previews, who has read it.
- **Media:** photos, videos, GIFs, round video messages, files, HD, view once, location, contacts, polls, events. Drop files on the window or paste a picture.
- **Voice messages:** record with `ctrl+r`, play at 1×, 1.5× or 2×, click the waveform to jump.
- **Stickers and emoji:** your recent and favorite stickers, sticker packs from a link, your own from any picture or video. Type `:` and a word for emoji.
- **Chats:** search in everything, pin, archive, mute, lists, lock, disappearing messages, drafts, export.
- **Groups and communities:** create, join with a link, members and admins, permissions, requests to join, invitation links with QR code.
- **Channels:** follow, react, make your own and post in it.
- **Status:** watch, answer, react, and share text, photos, videos and sound.
- **You:** profile, privacy, blocked contacts, your QR code, space used, three color themes.

### What WhatsApp keeps to your phone

| | |
|---|---|
| Calls | You see who calls and can decline. Talking needs your phone |
| View-once messages you get | WhatsApp does not send them to linked devices |
| Payments, two-step PIN, changing your number | Only on the phone |
| Who sees your status, exceptions in privacy settings | You can look, but change them on the phone |
| Broadcast lists | Forward to up to 30 chats at once instead |
| Searching for GIFs | Send a GIF file instead |

## Keys

`?` shows all of them. Everything also works with the mouse: right-click a chat or message for a menu.

| Key | |
|---|---|
| `ctrl+t` | Jump to a chat |
| `ctrl+n` | New chat, group or contact |
| `ctrl+f` | Search in the chat; `/` in the list searches everything |
| `alt+↑` `alt+↓` | Previous and next chat |
| `alt+1` to `alt+7` | Chats, status, channels, communities, calls, starred, settings |
| `ctrl+d` | Info about the person or group |
| `alt+enter` | New line |
| `ctrl+o` `ctrl+e` `ctrl+s` `ctrl+r` | Attach, emoji, stickers, record |
| `↑` in an empty line | Go to the messages: `r` answers, `e` reacts, `f` forwards, `s` stars, `d` deletes, `m` shows more |
| `esc` | One step back |

## Scripts

```sh
wa send ada "on my way"            # a contact, a group or a number
echo "backup done" | wa send "+91 98765 43210"
wa file ada photo.jpg "look"
wa unread --json                   # ends with 1 if there is nothing new
wa read "book club" 50
wa search ferry
```

A name that fits more than one chat is refused, so a message never goes to the wrong person by guessing.

### In tmux, a status bar or a dashboard

`wa panel` is a small list of the newest chats that needs no more than 30 columns. A click or `enter` opens the chat in
a tmux window.

The background process writes `~/.local/share/wa/unread` with three numbers: chats with something new, how many of
them mention you, and 1 if this computer is linked. When the numbers change it runs `~/.config/wa/on-unread CHATS MENTIONS`,
if you made such a program. To keep it connected while no window is open, touch `~/.local/share/wa/asked` at least
every three minutes and start `wa serve` if it is not running.

## How it works

One small background process holds the connection, so several windows can be open at once. It starts with the first
window and ends ten minutes after the last one, unless you turn on *Keep running to notify* in the settings or
a status bar asks for the number of unread chats.

What you read on your phone is read here too, and the other way round. After an update, open windows restart by
themselves and keep their chat and draft.

Your messages are in `~/.local/share/wa`, readable only by your user but not encrypted, so everybody who can use your
account on this computer can read them. The same folder has the keys of this linked device: don't share it. `wa logout`
unlinks the computer; delete the folder to remove the messages too.

wa talks only to WhatsApp. One exception: when you send a link, your computer opens that page to make the preview, like the
phone does. You can turn that off in the settings.

## Thanks

[whatsmeow](https://github.com/tulir/whatsmeow) speaks WhatsApp's protocol (MPL 2.0), [tcell](https://github.com/gdamore/tcell) draws
in the terminal. WhatsApp is a trademark of its owner. wa itself has the [MIT license](LICENSE).
