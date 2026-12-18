#!/usr/bin/env python3
"""A program that makes one VPN user on a Darban server, with the standard library only.

It sends users.create with a reference, asks again with the same reference and gets the same user back, and says
so plainly when the program has made as many users as the owner allowed (user_limit_reached).

The key of the program is read from the environment variable DARBAN_PROGRAM_KEY, never from the command line.

  On the server itself, as an account in the group darban-api:
    DARBAN_PROGRAM_KEY=drbp_... python3 darban_program.py --name alice --reference order-1001

  On another server, over SSH as darban-api with the key the owner added for this program:
    DARBAN_PROGRAM_KEY=drbp_... python3 darban_program.py --ssh darban-api@vpn.example.com \
        --ssh-identity ~/.ssh/darban_program --name alice --reference order-1001

Exit status: 0 the user is there; 3 the program may make no more users; 1 any other error.
"""

import argparse
import json
import os
import socket
import subprocess
import sys
import time
import uuid

SOCKET = "/run/darban/api.sock"


def send_socket(request):
    """One request on the socket: write it whole, close the writing side, read the answer to the end."""
    with socket.socket(socket.AF_UNIX) as conn:
        conn.settimeout(60)
        conn.connect(SOCKET)
        conn.sendall(request)
        conn.shutdown(socket.SHUT_WR)
        chunks = []
        while True:
            data = conn.recv(65536)
            if not data:
                break
            chunks.append(data)
    return b"".join(chunks)


def send_ssh(request, address, identity, options):
    """One request over SSH: the server runs the request given on standard input and answers on standard output."""
    command = ["ssh", "-T", "-o", "BatchMode=yes"]
    if identity:
        command += ["-i", identity]
    for option in options:
        command += ["-o", option]
    command.append(address)
    done = subprocess.run(command, input=request, stdout=subprocess.PIPE, timeout=90, check=False)
    return done.stdout


def call(args, verb, params, request_id):
    """Sends one request and returns the answer as a dict. A request that did not arrive is sent again with the
    same request_id, so it acts at most once; an answer that says it is still running is asked again after a while."""
    request = json.dumps({
        "verb": verb,
        "request_id": request_id,
        "program": {"key": args.key},
        "params": params,
    }).encode()
    for attempt in range(5):
        try:
            if args.ssh:
                raw = send_ssh(request, args.ssh, args.ssh_identity, args.ssh_option)
            else:
                raw = send_socket(request)
            answer = json.loads(raw)
        except (OSError, ValueError, subprocess.SubprocessError) as err:
            print(f"No answer ({err}); trying again with the same request_id.", file=sys.stderr)
            time.sleep(2 * (attempt + 1))
            continue
        if answer.get("error") in ("request_pending", "core_unavailable"):
            time.sleep(2 * (attempt + 1))
            continue
        return answer
    raise SystemExit("The server did not answer; nothing more is sent.")


def make_user(args):
    params = {"name": args.name, "duration": args.days, "reference": args.reference}
    # A new request_id for each request. The reference is what makes the user once: a second users.create with the
    # same reference, even days later and with another request_id, answers with the user it made.
    return call(args, "users.create", params, str(uuid.uuid4()))


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--name", required=True, help="the name of the user, such as alice")
    parser.add_argument("--reference", required=True, help="your own ID of the order or account, such as order-1001")
    parser.add_argument("--days", type=int, default=30, help="how many days the user works (default 30)")
    parser.add_argument("--ssh", metavar="darban-api@SERVER", help="send over SSH instead of the local socket")
    parser.add_argument("--ssh-identity", metavar="FILE", help="the private SSH key of this program")
    parser.add_argument("--ssh-option", metavar="OPTION", action="append", default=[], help="an ssh -o option")
    args = parser.parse_args()
    args.key = os.environ.get("DARBAN_PROGRAM_KEY", "")
    if not args.key:
        raise SystemExit("Set DARBAN_PROGRAM_KEY to the key of this program.")

    first = make_user(args)
    if first.get("error") == "user_limit_reached":
        print("This program has made as many users as the owner allowed. Ask the owner to raise the cap, "
              "or remove a user first.")
        return 3
    if first.get("status") != "ok":
        print(f"Refused: {first.get('error')} ({first.get('code')}): {first.get('detail', '')}", file=sys.stderr)
        return 1
    user = first["result"]
    print(f"user {user['id']} {user['name']}")

    # Asking again, as a program does after a timeout or a restart, gives the same user and makes no second one.
    again = make_user(args)
    if again.get("status") != "ok" or again["result"]["id"] != user["id"]:
        print(f"The same reference gave another answer: {again}", file=sys.stderr)
        return 1
    print(f"again {again['result']['id']} (the same user)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
