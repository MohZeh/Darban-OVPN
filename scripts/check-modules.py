#!/usr/bin/env python3
"""Checks how bin/darban is put together from its modules in lib/darban. It reads files; it runs no test.

1. bin/darban sources every module of lib/darban once, its screens in lib/darban/screens included, paths.sh first
   and config.sh second, by its absolute path where setup/install.sh places it (/usr/local/lib/darban/modules), each
   with a "# shellcheck source=" line naming the module.
2. No function is defined twice in the manager (bin/darban and its modules) and the libraries it sources
   (lib/common.sh, lib/ui.sh), except darban_error, which lib/ui.sh defines again on purpose.
3. Globals are assigned outside a function only in paths.sh and config.sh, and in bin/darban only DARBAN_VERSION,
   which the release, the update and the way back read there, and DARBAN_GEN, DARBAN_GEN_SEEN and DARBAN_GEN_ARGS,
   which make sure every file it sourced comes from one install. Every other module only defines functions.
4. A change whose title is a refactor ("refactor: ..." or "refactor(scope): ...") keeps the same set of functions as
   the commit it starts from: code moved between files, nothing gained or lost. This needs that commit and the
   title: TITLE='refactor: ...' python3 scripts/check-modules.py <base>. Without them, only 1, 2, 3 and 5 run.
5. What only OpenVPN has is used only behind the engine boundary: lib/darban/engine.sh and the modules it owns,
   lib/darban/sessions.sh and lib/darban/pki.sh. Anywhere else in the manager, outside comments, none of these
   appears: Easy-RSA, the management interface (mgmt_* and socat), the parsing of its status (connected_rows,
   CLIENT_LIST, "status 3"), the openvpn binary, a push line of server.conf, and the client-connect and
   client-disconnect lines. The other modules call the engine_* functions instead. ENGINE_ALLOWED lists the few
   exceptions, each with its reason.
"""
import collections
import os
import pathlib
import re
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parents[1]
MANAGER = 'bin/darban'
MODULES = 'lib/darban'
INSTALLED = '/usr/local/lib/darban/modules/'
LIBRARIES = ('lib/common.sh', 'lib/ui.sh')
OVERRIDDEN = {'darban_error'}
SOURCE = re.compile(r'^source ' + re.escape(INSTALLED) + r'(\S+\.sh)$')
FUNCTION = re.compile(r'^\s*(?:function\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*\(\)\s*\{')
REFACTOR = re.compile(r'^refactor(\([^)]*\))?!?:')
FIRST = ('paths.sh', 'config.sh')
GLOBALS = {f'{MODULES}/{name}' for name in FIRST}
MANAGER_GLOBALS = {'DARBAN_VERSION', 'DARBAN_GEN', 'DARBAN_GEN_SEEN', 'DARBAN_GEN_ARGS'}
ASSIGNMENT = re.compile(r'^([A-Za-z_][A-Za-z0-9_]*)(?:\[[^]]*\])?\+?=')
DECLARATION = re.compile(r'^(?:declare|typeset|readonly|export|local)\b')
ENGINE = {f'{MODULES}/{name}' for name in ('engine.sh', 'sessions.sh', 'pki.sh')}
ENGINE_DETAILS = {
    'Easy-RSA': re.compile(r'\brun_easyrsa\b|\bDARBAN_EASYRSA\b|\beasyrsa\b'),
    'the management interface': re.compile(r'\bmgmt_[a-z_]+\b|\bsocat\b'),
    'the status of the management interface': re.compile(r'\bconnected_rows\b|\bCLIENT_LIST\b|status 3\b'),
    'the openvpn binary': re.compile(r'(?<![\w/-])openvpn\s+--'),
    'a push line': re.compile(r'(?<![\w-])push "'),
    'the connection event lines': re.compile(r'\bclient-(?:connect|disconnect)\b'),
}
# A restore makes the CRL of the CA it restores with Easy-RSA, in a staging folder of its own, before that CA is the
# server's: as setup does, outside the running engine.
ENGINE_ALLOWED = {(f'{MODULES}/restore.sh', 'Easy-RSA')}


def git(*args):
    return subprocess.run(['git', '-C', str(ROOT), *args], capture_output=True, text=True, encoding='utf-8')


def functions(text):
    return [match.group(1) for line in text.splitlines() if (match := FUNCTION.match(line))]


def module_paths():
    return sorted(p.relative_to(ROOT).as_posix() for p in (ROOT / MODULES).rglob('*.sh'))


def source_problems():
    problems = []
    lines = (ROOT / MANAGER).read_text(encoding='utf-8').splitlines()
    sourced = []
    for number, line in enumerate(lines):
        if (match := SOURCE.match(line)):
            name = match.group(1)
            sourced.append(name)
            if number == 0 or lines[number - 1] != f'# shellcheck source={MODULES}/{name}':
                problems.append(f'{MANAGER}:{number + 1}: no "# shellcheck source={MODULES}/{name}" line above it')
    on_disk = [path[len(MODULES) + 1:] for path in module_paths()]
    for name, count in collections.Counter(sourced).items():
        if count > 1:
            problems.append(f'{MANAGER}: sources {name} {count} times')
    for name in sorted(set(sourced) - set(on_disk)):
        problems.append(f'{MANAGER}: sources {INSTALLED}{name}, which {MODULES} does not have')
    for name in sorted(set(on_disk) - set(sourced)):
        problems.append(f'{MODULES}/{name}: {MANAGER} never sources it from {INSTALLED}')
    for place, name in enumerate(FIRST):
        if name in on_disk and (len(sourced) <= place or sourced[place] != name):
            problems.append(f'{MANAGER}: {name} must be module number {place + 1} of those it sources')
    return problems, len(sourced)


def top_level(text):
    """The lines outside every function, with their numbers, without comments and empty lines."""
    lines = text.splitlines()
    number = 0
    while number < len(lines):
        line = lines[number]
        if FUNCTION.match(line) and not line[:1].isspace():
            if not (line.rstrip().endswith('}') and line.count('{') <= line.count('}')):
                number += 1
                while number < len(lines) and lines[number].rstrip() != '}':
                    number += 1
            number += 1
            continue
        if line.strip() and not line.lstrip().startswith('#'):
            yield number + 1, line
        number += 1


def global_problems(files):
    problems = []
    for path, text in files.items():
        if path in GLOBALS or path in LIBRARIES:
            continue
        for number, line in top_level(text):
            assigned = ASSIGNMENT.match(line)
            if path == MANAGER:
                if DECLARATION.match(line) or (assigned and assigned.group(1) not in MANAGER_GLOBALS):
                    problems.append(f'{path}:{number}: a global outside a function; only {" and ".join(sorted(GLOBALS))} '
                                    f'assign them, and {MANAGER} only {", ".join(sorted(MANAGER_GLOBALS))}')
            elif assigned or DECLARATION.match(line):
                problems.append(f'{path}:{number}: a global outside a function; only {" and ".join(sorted(GLOBALS))} assign them')
            else:
                problems.append(f'{path}:{number}: runs "{line.strip()[:60]}" when sourced; a module only defines functions')
    return problems


def engine_problems(files):
    problems = []
    for path, text in files.items():
        if path in ENGINE or path in LIBRARIES:
            continue
        for number, line in enumerate(text.splitlines(), 1):
            if line.lstrip().startswith('#'):
                continue
            for what, pattern in ENGINE_DETAILS.items():
                if (path, what) not in ENGINE_ALLOWED and pattern.search(line):
                    problems.append(f'{path}:{number}: uses {what}, which only {MODULES}/engine.sh and the modules it '
                                    f'owns may use; call an engine_* function')
    return problems


def duplicate_problems(files):
    where = collections.defaultdict(list)
    for path, text in files.items():
        for name in functions(text):
            where[name].append(path)
    problems = []
    for name, paths in sorted(where.items()):
        if len(paths) > 1 and not (name in OVERRIDDEN and set(paths) <= set(LIBRARIES)):
            problems.append(f'{name}() is defined {len(paths)} times: {", ".join(paths)}')
    return problems, set(where)


def base_functions(base):
    listed = git('ls-tree', '-r', '--name-only', base, '--', MANAGER, MODULES, *LIBRARIES)
    if listed.returncode != 0:
        return None
    names = set()
    for path in listed.stdout.split():
        if path == MANAGER or path in LIBRARIES or path.endswith('.sh'):
            names.update(functions(git('show', f'{base}:{path}').stdout))
    return names


def main():
    base = sys.argv[1] if len(sys.argv) > 1 else ''
    title = os.environ.get('TITLE', '').strip().splitlines()[0:1]
    title = title[0] if title else ''
    problems, sourced = source_problems()
    files = {path: (ROOT / path).read_text(encoding='utf-8') for path in (MANAGER, *module_paths(), *LIBRARIES)}
    found, names = duplicate_problems(files)
    problems += found
    problems += global_problems(files)
    problems += engine_problems(files)
    compared = 'not compared with a base'
    if base and not re.fullmatch(r'0+', base) and REFACTOR.match(title):
        before = base_functions(base)
        if before is None:
            problems.append(f'no commit {base} in this clone, so the functions of this refactor cannot be compared')
        else:
            compared = f'as a refactor, compared with the {len(before)} of {base[:12]}'
            for name in sorted(before - names):
                problems.append(f'{name}() is gone: a refactor keeps every function')
            for name in sorted(names - before):
                problems.append(f'{name}() is new: a refactor adds no function')
    elif base:
        compared = 'not compared: the title is not a refactor'
    for problem in problems:
        print(f'ERROR: {problem}', file=sys.stderr)
    print(f'Modules: {sourced} sourced, {len(names)} functions, {compared}; {len(problems)} problem(s).')
    return 1 if problems else 0


if __name__ == '__main__':
    sys.exit(main())
