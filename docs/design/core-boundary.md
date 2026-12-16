# The boundary of the core

The core has one job: **running the VPN server**. The owner decided this on 2026-12-16
([#227](https://github.com/MohZeh/Darban-OVPN/issues/227)).

A web panel, a bot and a shop are separate programs. They use the core through its contract, [`api/v1`](../../api/v1/README.md),
and they adapt to it. The core does not know them by name, and waits for none of them.

## What is inside, and what is outside

| Inside the core | Outside, in the program that needs it |
| --- | --- |
| Certificates, profiles, and the files and links that hand them out | A shop's pages, and the messages to its customers |
| Users: their volume, days, start, reset and profiles | Customers: who they are, what they bought, how to reach them |
| Plans and add-ons, as limits ready to use | The price of a plan, credit, balances, invoices and payments |
| Connections, usage and their limits | Reports on sales and income |
| The persons who manage the server, their roles and their sign-in | Which chat account belongs to which person |
| Settings, the firewall, DNS, the certificate of the link page | A panel's own address, certificate and firewall rules |
| Backup, restore and updates of the core, and sending a backup away | Backup and updates of the other program |
| The way in for a program, and what each may do ([#134](https://github.com/MohZeh/Darban-OVPN/issues/134), planned) | How a program decides what its own users may do |

## How a program works with the core

- It asks through `api/v1`, and never reads or writes the core's files.
- It keeps its own data in its own place, and refers to the core's by ID: the price of a plan by the plan's ID, a
  customer by the user's ID.
- It decides first, then asks. A shop takes the payment, then asks for the user. The core checks what it can know: the
  request, the limits and the server. It cannot check a payment.
- It may ask twice after a lost answer. A `request_id` makes the second request return the first answer.
- When it is stopped or removed, the VPN goes on working.

## Where does a new feature go?

Ask one question: **would a server without any other program still need it?** If yes, it belongs in the core. If no, it
belongs to the program that needs it.

| Feature | Would a server alone need it? | So |
| --- | --- | --- |
| Suspend a user | Yes. The owner does it from the SSH menu too. | In the core. |
| Suspend a user who has not paid | Only the second half is new, and a server alone knows no payment. | The shop decides, and asks the core to suspend. |
| Send the newest backup to Telegram | Yes. A server alone must not keep its only backup on itself. | In the core, though it speaks to Telegram. |
| Answer a user who writes to a bot | No. | In the bot. |

Sometimes a program needs something the core does not give. Then the core may get a small, neutral part that any program
can use, such as a limit on the number of active users, and never the rule of one program, such as what an agent pays.

## What keeps it so

- `scripts/check-modules.py` refuses the words of selling, and the names of other programs, in `api`, `internal`, `lib`,
  `bin` and `cmd`. The few places where such a word means something else are listed there, each with its reason.
- Codes that only a sale raised stay in the table of errors as "retired", and their numbers are not used again.
- What was designed or built here and belongs elsewhere is in [Work for other programs](work-for-other-programs.md), with
  links to the code as it was.
