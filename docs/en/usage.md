# Everyday tasks

[Back to README](../../README.md) · [فارسی](../fa/usage.md)

Open the menu with:

```bash
sudo darban
```

The top of the menu shows the state of the server, the [blocklist](glossary.md#blocklist-crl), your clients and any problem that needs attention.

## How to answer

- **In a list of options:** the line `Enter: ...` says what Enter does now. To choose another option, press `↑`/`↓` or its number, then Enter. `Esc` cancels. Moving alone does nothing.
- **In a question with a suggestion:** Enter accepts what is in the brackets.
- **In a question without a suggestion:** Enter alone cancels.

Risky questions start on the safe answer. Persian digits work too.

## Add a person or device

1. Press `1` **Create client**, and type a name such as `ali-phone`. It becomes a user with one profile.
2. Choose how to send the profile. See [Sharing a profile](sharing.md).

Each profile is one device. A second device that connects with the same profile disconnects the first, so give each device its own profile: add one to the person's user in `2` **Users and profiles**. Then you can revoke one device without affecting the others.

## See who is connected

Press `3` **Connected now**. It shows each client's address, how long it has been connected, and the traffic of this session, down and up. The top of the menu also counts them, and the table of certificates (`c` in menu `2`) marks them as connected.

## Users and profiles

Press `2` **Users and profiles**. It lists the users, 20 to a page. Type a user's number to open it, or part of a name, a user's ID or a profile's ID to search. A user shows its profiles, and lets you:

- add a profile for one more device. It gets a certificate of its own, and is shared as a new client is.
- rename the user or a profile, in any language. The certificates do not change.
- revoke a profile (permanent). It stays listed, as revoked.
- remove a profile. It is revoked first, then hidden from the lists.

Type `c` in the list to see the certificates. The table shows who is valid, when each certificate expires, and when each device was last seen: `now`, `12 min ago`, or `never`, which means not since [connection events](advanced.md#connection-events) were turned on. The end of a session counts when the server closes it, which can be up to about two minutes after the device went away. Revoked clients are hidden, and the tool offers to show them. `sudo darban list` prints the same table.

## Send a profile again

For example, after a new phone or a changed server address:

1. Press `5` **Share a profile**.
2. Choose the client and the way to send it.

## Remove a person or device

1. Press `4` **Revoke client (permanent)**, and choose the client.
2. Press `2` to move to the revoke option, then Enter.

The old profile can no longer connect, on any device. The tool also ends the open connection of that client alone, while other users stay connected. If ending that one connection is not possible, for example on a server this tool did not set up, the tool says so and asks whether to restart OpenVPN, which drops everyone for a few seconds. If you answer No, the open connection can last up to an hour. This cannot be undone, but you can later create a new client with the same name.

Revoking also ends the open links of that client and deletes the copies of its profile kept on the server. If the link service holds the link files at that moment, the revocation still finishes and the tool says `link cleanup unfinished`. Then run **Maintenance › Fix the blocklist**, or `sudo darban repair-crl`. Until then, the menu and the diagnostics name the client, and a new client with that name cannot be created.

## See a link again, cancel it, or delete a file left on the server

Press `6` **Links and files**. It lists the open links, with the time left and whether the file was downloaded, and then the profile files kept on the server, with the time left and whether the file was read. Choose one, and the tool shows what you can do with it:

- **A link:** show it again and copy it, if you lost it, or cancel it. A link made before `v1.0.0-rc.8` cannot be shown again.
- **A file:** show the download commands again and copy one, or delete the file after you confirm.

A number alone never removes anything. The client keeps working either way. A link's password is not kept, so it cannot be shown again.

## Change the server address, protocol or port

Open **7 Settings**:

- `1` **Server address**
- `2` **OpenVPN protocol**: UDP only, TCP only, or both, and their ports. UDP is the default and the fastest. Choose TCP, or both, only when a network your clients use blocks UDP; see [UDP, TCP or both](advanced.md#udp-tcp-or-both).

After changing either one, send the profiles again, because each profile holds the address, protocol and port it was made with. A new port must also be open in your provider's firewall.

The same menu holds the sharing settings: `3` **Shares expire after**, for links and files kept on the server, `4` **Link port** and `5` **Link certificate**. `6` **Advanced** holds the VPN settings; see [Advanced settings](advanced.md#advanced-settings). `7` **Blocked destinations** keeps VPN clients from reaching the addresses of chosen countries, such as Iran, Russia or China, or addresses of your own, through this server, so those sites never see its address, and can send the sites of those countries outside the VPN, so they still open; see [Blocked destinations](advanced.md#blocked-destinations). `8` **DNS on this server** makes clients ask this server for names, with its own settings; see [DNS on this server](advanced.md#dns-on-this-server).

## Update the tool

Run the install command again, or use **9 Setup**, then `2` **Check for updates**:

```bash
sudo darban update
```

Only the tool changes, and clients stay as they are. OpenVPN does not restart, except once, when an update turns on [connection events](advanced.md#connection-events): connected users then drop for a few seconds and reconnect by themselves, and the update says so first. If the earlier install lacks a rule the new version needs, such as the TCP MSS limit, the update adds it. It also moves the TCP MSS limit to the default, `1330`, unless you set another value in **Settings › Advanced › TCP MSS**. To go back, use **9 Setup**, then `4` **Restore previous version**. Going back to a version without connection events removes their units first; the event script and its lines in `server.conf` stay, so every client still connects, and the tool shows the command that removes them.

## Check the server

Open **8 Maintenance**, then `1` **Diagnostics**. It starts with one line that says whether all checks passed, then lists only what needs attention, each with what to do; **Show all checks** shows the whole list. Or run this for the whole list:

```bash
sudo darban status
```

The exit status is `1` when a check found a problem, and `0` otherwise, so scripts can use it too. Warnings do not change it. When the output is cut short, as with `| head`, the checks stop there and the status is `141`, as with any command; it is then neither a pass nor a fail. The checks run on the server, so they cannot see your provider's firewall. If something is wrong, see [Troubleshooting](troubleshooting.md).

**Back up the CA now**, item `4` of the same menu, makes an encrypted backup of the CA, and sets the key for automatic ones; see [Backup](advanced.md#backup).

## Remove the tool

Open **9 Setup**:

- `5` **Uninstall this tool only:** OpenVPN keeps running.
- `6` **Remove everything:** the tool, OpenVPN, and every client. Every profile stops working, unless you restore the backup.

See [what each one removes](advanced.md#what-removal-does).

## All commands

```bash
sudo darban                # menu
sudo darban --no-clear     # menu that never clears the screen
sudo darban list           # active clients
sudo darban list --all     # including revoked clients
sudo darban connected      # clients connected right now
sudo darban status         # diagnostics checklist
sudo darban repair-crl     # publish a fresh blocklist and finish a revocation
sudo darban update         # check for a release and install it
sudo darban enable-events  # turn on connection events (one OpenVPN restart)
sudo darban about          # version, project address and contact
sudo darban uninstall      # remove only this tool
sudo darban remove-all     # remove this tool, OpenVPN, the CA and profiles
sudo darban version
sudo darban help
```

The menu closes after 15 minutes without input. Each color has one meaning: cyan for the keys to press, magenta for what to type or do, green, yellow and red for success, warnings and errors, and red for menu items that cannot be undone. Every message also has its own symbol and words, so it reads the same without colors. `NO_COLOR=1` turns colors off. Actions are recorded in the system journal: `sudo journalctl -t darban`.
