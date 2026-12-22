#!/usr/bin/env python3
# Copyright ThePhaseless 2026
# SPDX-License-Identifier: MPL-2.0

"""Writes internal/provider/settings.json, the table the settings resources are
built from, for the Bazarr version in supported_bazarr_version.env.

A setting is in the table when Bazarr's web UI writes it. Its type and allowed
values come from the validators in Bazarr's config.py. Descriptions are ours:
edit them in settings.json and this script keeps them. A setting without one
gets the label the UI gives it.

The script reads Bazarr's source and never runs it. It fails, and writes
nothing, when a setting is gone or takes fewer values than before, unless
--allow-breaking is given. It also fails when a setting has no place: one the UI
writes and config.py does not validate, or one config.py validates that is
neither in the UI nor listed here.
"""

import argparse
import ast
import io
import json
import re
import sys
import tarfile
import urllib.request
from pathlib import Path

PROVIDER = Path(__file__).resolve().parent.parent / "internal/provider"

# Settings the UI writes that the provider leaves out.
EXCLUDED = {
    "auth.apikey": "the provider's own credential",
}
# Settings the UI does not write either. One it starts to write joins the table.
UNWRITTEN = {
    "general.flask_secret_key": "Bazarr generates it and never returns it",
    "plex.server_connections": "a list Bazarr fills when the UI shows the servers; config.py does not validate it",
    "subsync.checker": "the parent of two other settings",
    **dict.fromkeys(
        ("animetosho.anidb_api_client", "animetosho.anidb_api_client_ver", "general.use_scenename", "subsync.checker.blacklisted_languages"),
        "nothing in Bazarr reads it"),
    **dict.fromkeys(
        ("plex.token", "plex.username", "plex.email", "plex.user_id", "plex.auth_method", "plex.encryption_key", "plex.client_identifier"),
        "the Plex sign-in, which runs in a browser"),
    **dict.fromkeys(
        ("plex.ip", "plex.port", "plex.ssl", "plex.apikey", "plex.disable_auto_migration",
         "plex.migration_attempted", "plex.migration_successful", "plex.migration_timestamp"),
        "the Plex login before the browser sign-in; no field in the UI"),
    **dict.fromkeys(
        ("postgresql.enabled", "postgresql.host", "postgresql.port", "postgresql.database",
         "postgresql.username", "postgresql.password", "postgresql.url"),
        "read before Bazarr starts; no field in the UI"),
}
# Settings the UI changes in another way than by their key.
EXTRA = {
    "general.subzero_mods": "written as subzero-<mod>",
    "plex.server_machine_id": "the server picker writes these through /api/plex/select-server",
    "plex.server_name": "",
    "plex.server_url": "",
    "plex.server_local": "",
}
SECRET = re.compile(r"(password|passkey|api_?key|_keys?|token|secret|passphrase|cookies|username|email)$")


def constants(tree):
    return {
        node.targets[0].id: node.value
        for node in tree.body
        if isinstance(node, ast.Assign) and isinstance(node.targets[0], ast.Name)
    }


def read_rules(config):
    """Returns the type and allowed values of each setting in config.py."""
    names = constants(ast.parse(config))

    def value(node):
        if isinstance(node, ast.Name):
            return node.id if node.id == "NoneType" or node.id not in names else value(names[node.id])
        if isinstance(node, (ast.List, ast.Tuple)):
            return [value(item) for item in node.elts]
        return ast.literal_eval(node)

    rules = {}
    for call in names["validators"].elts:
        args = {k.arg: value(k.value) for k in call.keywords if k.arg in ("is_type_of", "is_in", "gte", "lte")}
        types = args.get("is_type_of")
        types = set(types if isinstance(types, list) else [types])
        types.discard("NoneType")
        if "list" in types:
            rule = {"type": "set"}
        elif "str" in types:
            rule = {"type": "string"}
        elif types in ({"bool"}, {"int"}):
            rule = {"type": types.pop()}
        elif "float" in types:
            rule = {"type": "float"}
        else:
            rule = {"type": "unsupported"}
        if "is_in" in args:
            # Bazarr's None is an empty string here.
            rule["values"] = ["" if v is None else v for v in args["is_in"]]
        if "gte" in args:
            rule["min"] = args["gte"]
        if "lte" in args:
            rule["max"] = args["lte"]
        rules |= {value(name): rule for name in call.args}
    return rules


def read_ui(files):
    """Returns the settings the web UI writes, by key, as (label, is a password
    field), and the providers and integrations it lists, by key, with their name."""
    settings, listed = {}, {}
    for path, text in files.items():
        for key in re.findall(r'"settings-(\w+-\w[\w-]*)"', text):
            settings.setdefault(key.replace("-", "."), ("", False))
        # An element and its props, up to the next element.
        for tag, props, key in re.findall(
            r'<([A-Z]\w*)((?:(?!<[A-Z]).)*?settingKey=\{?"settings-([\w-]+)"(?:(?!<[A-Z]|</).)*)', text, re.S
        ):
            label = re.search(r'\blabel=\{?"([^"]+)"', props)
            key = key.replace("-", ".")
            before, password = settings.get(key, ("", False))
            settings[key] = (label[1] if label else before, password or tag == "Password")
        if not path.endswith("Settings/Providers/list.tsx"):
            continue
        for name in ("ProviderList", "IntegrationList"):
            block = text.split(f"export const {name}", 1)[1].split("\n];", 1)[0]
            listed[name] = {}
            section = None
            for kind, key, label in re.findall(
                r'(?:type:\s*"(\w+)",\s*)?\bkey:\s*"(\w+)",?\s*(?:(?:defaultValue: [^\n]*\s*)?name:\s*"((?:[^"\\]|\\.)*)")?', block
            ):
                if not kind:
                    section = key
                    listed[name][key] = label or key.capitalize()
                elif kind != "testbutton":
                    settings[f"{section}.{key}"] = (label or key.replace("_", " ").capitalize(), kind == "password")
    return settings, listed


def build(config, files, old):
    """Returns the table, with the descriptions of the old one."""
    rules = read_rules(config)
    written, listed = read_ui(files)
    providers, integrations = listed.get("ProviderList"), listed.get("IntegrationList")
    ui = "\n".join(files.values())
    mods = set(re.findall(r'"subzero-(\w+)"', ui)) - {"color"} | {f"color(name={c})" for c in re.findall(r'value: buildColor\("([\w-]+)"\)', ui)}
    if not providers or not integrations or len(mods) < 2:
        raise SystemExit("found no providers, integrations or subzero mods in the UI source")
    written = {key: ("", False) for key in EXTRA} | written
    unplaced = sorted(k for k in written if k not in EXCLUDED and rules.get(k, {}).get("type", "unsupported") == "unsupported")
    if unplaced:
        raise SystemExit("the UI writes settings that config.py does not validate, or as an unknown type: " + ", ".join(unplaced))
    unknown = sorted(rules.keys() - written.keys() - EXCLUDED.keys() - UNWRITTEN.keys())
    if unknown:
        raise SystemExit("config.py validates settings this script does not find in the UI; cover them or add them to UNWRITTEN: " + ", ".join(unknown))

    # Bazarr takes any name here and ignores one it does not know.
    lists = {
        "general.enabled_providers": providers,
        "general.enabled_integrations": integrations,
        "general.subzero_mods": mods,
        "subsync.checker.blacklisted_providers": providers,
    }
    table = {}
    for dotted in sorted(written.keys() - EXCLUDED.keys()):
        section, key = dotted.split(".", 1)
        label, password = written[dotted]
        rule = dict(rules[dotted])
        if dotted in lists:
            rule |= {"type": "set", "known": sorted(lists[dotted])}
        if key.startswith("path_mappings"):
            rule["type"] = "mappings"
        if password or SECRET.search(key):
            rule["sensitive"] = True
        before = old.get(section, {"settings": {}})
        entry = table.setdefault(section, {
            "description": before.get("description") or (
                f"Manages the {providers[section]} subtitle provider." if section in providers
                else f"Manages the {section} settings of Bazarr."),
            "settings": {},
        })
        rule["description"] = before["settings"].get(key, {}).get("description") or (
            (label or key.replace("_", " ").capitalize()).rstrip(".") + ".")
        entry["settings"][key] = rule
    return table


def breaking(old, new):
    """Returns what a configuration valid for the old table may lose."""
    found = []
    for section, entry in old.items():
        for key, was in entry["settings"].items():
            now = new.get(section, {"settings": {}})["settings"].get(key)
            name = f"{section}.{key}"
            if now is None:
                found.append(f"{name} is gone")
                continue
            if now["type"] != was["type"]:
                found.append(f"{name} is a {now['type']}, was a {was['type']}")
            if "values" in now:
                lost = [repr(v) for v in was["values"] if v not in now["values"]] if "values" in was else ["any other value"]
                if lost:
                    found.append(f"{name} no longer takes {', '.join(lost)}")
            if now.get("min", float("-inf")) > was.get("min", float("-inf")) or now.get("max", float("inf")) < was.get("max", float("inf")):
                found.append(f"{name} takes a narrower range")
            if now.get("sensitive") and not was.get("sensitive"):
                found.append(f"{name} is now sensitive")
    return found


def download(version):
    """Returns Bazarr's config.py and its UI sources, by path, at a release tag."""
    url = f"https://codeload.github.com/morpheus65535/bazarr/tar.gz/refs/tags/v{version}"
    with urllib.request.urlopen(url, timeout=60) as response:
        archive = tarfile.open(fileobj=io.BytesIO(response.read()))
    with archive:
        return sources((m.name.split("/", 1)[-1], lambda m=m: archive.extractfile(m).read().decode()) for m in archive if m.isfile())


def read_tree(root):
    return sources((p.relative_to(root).as_posix(), p.read_text) for p in Path(root).rglob("*") if p.is_file())


def sources(entries):
    config, files = "", {}
    for path, read in entries:
        if path == "bazarr/app/config.py":
            config = read()
        elif path.startswith("frontend/src/") and path.endswith((".ts", ".tsx")) and ".test." not in path:
            files[path] = read()
    return config, files


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--src", help="read this Bazarr source tree instead of downloading the release")
    parser.add_argument("--allow-breaking", action="store_true", help="write the table even when settings are gone or take fewer values")
    args = parser.parse_args()

    env = (PROVIDER / "supported_bazarr_version.env").read_text()
    version = re.search(r"^BAZARR_VERSION=(\d+\.\d+\.\d+)$", env, re.M)[1]
    path = PROVIDER / "settings.json"
    old = json.loads(path.read_text()) if path.exists() else {}
    new = build(*(read_tree(args.src) if args.src else download(version)), old)
    found = breaking(old, new)
    if found and not args.allow_breaking:
        raise SystemExit(f"Bazarr {version} breaks settings of the provider; rerun with --allow-breaking to accept:\n  " + "\n  ".join(found))
    path.write_text(json.dumps(new, indent=2, ensure_ascii=False) + "\n")


if __name__ == "__main__":
    main()
