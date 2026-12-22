#!/usr/bin/env python3
# Copyright ThePhaseless 2026
# SPDX-License-Identifier: MPL-2.0

"""Tests of settings_table.py on small sources in the shape of Bazarr's."""

import unittest

import settings_table

# Rules of the settings the script expects in every release.
BASE_RULES = """
    Validator('general.enabled_providers', must_exist=True, default=[], is_type_of=list),
    Validator('general.enabled_integrations', must_exist=True, default=[], is_type_of=list),
    Validator('general.subzero_mods', must_exist=True, default='', is_type_of=(str, list)),
    Validator('plex.server_machine_id', must_exist=True, default='', is_type_of=str),
    Validator('plex.server_name', must_exist=True, default='', is_type_of=str),
    Validator('plex.server_url', must_exist=True, default='', is_type_of=str),
    Validator('plex.server_local', must_exist=True, default=False, is_type_of=bool),
    Validator('acme.login', must_exist=True, default='', is_type_of=str),
    Validator('acme.pin', must_exist=True, default='', is_type_of=str),
    Validator('anidb.api_client', must_exist=True, default='', is_type_of=str),
"""
LISTS = """
export const ProviderList: Readonly<ProviderInfo[]> = [
  {
    key: "acme",
    name: "Acme Subs",
    inputs: [
      {
        type: "text",
        key: "login",
        name: "Login name",
      },
      {
        type: "password",
        key: "pin",
      },
      {
        type: "testbutton",
        key: "acme_test",
      },
    ],
  },
  {
    key: "plain",
  },
];

export const IntegrationList: Readonly<ProviderInfo[]> = [
  {
    key: "anidb",
    name: "AniDB",
    inputs: [
      {
        type: "text",
        key: "api_client",
        name: "API Client",
      },
    ],
  },
];
"""
MODS = """
const keys = ["settings-general-enabled_providers", "settings-general-enabled_integrations"];
<Check label="OCR Fixes" settingKey="subzero-OCR_fixes"></Check>
<Selector settingKey="subzero-color"></Selector>
const colors = [{ label: "White", value: buildColor("white") }];
"""


def config(rules=""):
    return f"""
import os
HOURS_IN_A_DAY = 24
FREQUENCIES = [6, HOURS_IN_A_DAY]
def validate(value):
    raise RuntimeError("this file is read, never run")
validators = [{BASE_RULES}{rules}]
settings = validate(os.environ)
"""


def build(rules="", ui="", old=None):
    files = {"frontend/src/pages/Settings/Providers/list.tsx": LISTS, "frontend/src/mods.tsx": MODS, "frontend/src/page.tsx": ui}
    return settings_table.build(config(rules), files, old or {})


class Rules(unittest.TestCase):
    def rule(self, args):
        return settings_table.read_rules(config(f"Validator('a.b', must_exist=True, default=1, {args}),"))["a.b"]

    def test_types(self):
        for types, want in {
            "bool": "bool",
            "int": "int",
            "str": "string",
            "(int, str)": "string",
            "(str, NoneType)": "string",
            "list": "set",
            "(str, list)": "set",
            "float": "float",
            "(int, float)": "float",
            "dict": "unsupported",
        }.items():
            with self.subTest(types):
                self.assertEqual(self.rule(f"is_type_of={types}"), {"type": want})

    def test_none_is_an_empty_string(self):
        self.assertEqual(self.rule("is_type_of=(NoneType, str), is_in=[None, 'basic']"), {"type": "string", "values": ["", "basic"]})

    def test_range(self):
        self.assertEqual(self.rule("is_type_of=int, gte=0, lte=100"), {"type": "int", "min": 0, "max": 100})

    def test_constants(self):
        self.assertEqual(self.rule("is_type_of=int, is_in=[1, HOURS_IN_A_DAY]"), {"type": "int", "values": [1, 24]})
        self.assertEqual(self.rule("is_type_of=int, is_in=FREQUENCIES"), {"type": "int", "values": [6, 24]})

    def test_one_validator_for_two_settings(self):
        rules = settings_table.read_rules(config("Validator('a.b', 'a.c', is_type_of=int),"))
        self.assertEqual((rules["a.b"], rules["a.c"]), ({"type": "int"}, {"type": "int"}))


class Build(unittest.TestCase):
    def test_table(self):
        table = build(
            "Validator('general.path_mappings', is_type_of=list), Validator('subsync.checker.blacklisted_providers', is_type_of=list),",
            'const key = "settings-general-path_mappings"; <Chips settingKey="settings-subsync-checker-blacklisted_providers"></Chips>',
        )
        self.assertEqual(list(table), sorted(table))
        self.assertEqual(table["acme"], {
            "description": "Manages the Acme Subs subtitle provider.",
            "settings": {
                "login": {"type": "string", "description": "Login name."},
                "pin": {"type": "string", "sensitive": True, "description": "Pin."},
            },
        })
        general = table["general"]["settings"]
        self.assertEqual(general["enabled_providers"]["known"], ["acme", "plain"])
        self.assertEqual(general["enabled_integrations"]["known"], ["anidb"])
        self.assertEqual((general["subzero_mods"]["type"], general["subzero_mods"]["known"]), ("set", ["OCR_fixes", "color(name=white)"]))
        self.assertEqual(general["path_mappings"]["type"], "mappings")
        self.assertEqual(table["subsync"]["settings"]["checker.blacklisted_providers"]["known"], ["acme", "plain"])

    def test_sensitive(self):
        keys = {
            "code": '<Password label="Code" settingKey="settings-auth-code"></Password>',
            "bare": '<Password settingKey="settings-auth-bare"></Password><Text label="Bare" settingKey="settings-auth-bare"></Text>',
            **{key: f'<Text label="X" settingKey="settings-auth-{key}"></Text>' for key in (
                "oidc_client_secret", "webhook_secret", "passphrase", "oidc_client_secret_file", "oidc_client_id")},
        }
        settings = build("".join(f"Validator('auth.{key}', is_type_of=str)," for key in keys), "\n".join(keys.values()))["auth"]["settings"]
        self.assertEqual(
            {key for key, rule in settings.items() if rule.get("sensitive")},
            {"code", "bare", "oidc_client_secret", "webhook_secret", "passphrase"})
        self.assertEqual(settings["bare"]["description"], "Bare.")

    def test_edited_description_survives(self):
        old = build()
        old["acme"]["description"] = "Our section."
        old["acme"]["settings"]["login"]["description"] = "Our setting."
        self.assertEqual(build(old=old), old)

    def test_excluded_setting_is_left_out(self):
        table = build(
            "Validator('auth.apikey', is_type_of=str), Validator('auth.type', is_type_of=str),",
            '<Text settingKey="settings-auth-apikey"></Text><Text settingKey="settings-auth-type"></Text>')
        self.assertEqual(list(table["auth"]["settings"]), ["type"])

    def test_unwritten_setting_joins_when_the_ui_writes_it(self):
        rule = "Validator('postgresql.host', is_type_of=str),"
        self.assertNotIn("postgresql", build(rule))
        self.assertIn("postgresql", build(rule, 'const key = "settings-postgresql-host";'))

    def test_ui_setting_without_a_usable_rule_stops(self):
        ui = '<Text label="New" settingKey="settings-general-brand_new"></Text>'
        for rules in ("", "Validator('general.brand_new', is_type_of=dict),"):
            with self.subTest(rules), self.assertRaisesRegex(SystemExit, "does not validate.*general.brand_new"):
                build(rules, ui)

    def test_unplaced_rule_stops(self):
        with self.assertRaisesRegex(SystemExit, "UNWRITTEN: general.brand_new$"):
            build("Validator('general.brand_new', is_type_of=int),")

    def test_missing_lists_stop(self):
        lists = "frontend/src/pages/Settings/Providers/list.tsx"
        empty = LISTS.split("export const IntegrationList")[0] + "export const IntegrationList = [\n];"
        for name, files in {
            "no lists": {"frontend/src/mods.tsx": MODS},
            "no integrations": {lists: empty, "frontend/src/mods.tsx": MODS},
            "no mods": {lists: LISTS},
        }.items():
            with self.subTest(name), self.assertRaisesRegex(SystemExit, "found no providers"):
                settings_table.build(config(), files, {})


class Breaking(unittest.TestCase):
    def breaking(self, was, now):
        def table(rule):
            return {"a": {"settings": {"b": rule} if rule else {}}}
        return settings_table.breaking(table(was), table(now))

    def test_reported(self):
        number = {"type": "int", "min": 0, "max": 10}
        for name, was, now, want in (
            ("missing", number, None, "a.b is gone"),
            ("type", {"type": "int"}, {"type": "string"}, "a.b is a string, was a int"),
            ("lost value", {"type": "string", "values": ["", "x"]}, {"type": "string", "values": ["x"]}, "a.b no longer takes ''"),
            ("new enum", {"type": "string"}, {"type": "string", "values": ["x"]}, "a.b no longer takes any other value"),
            ("higher minimum", number, number | {"min": 1}, "a.b takes a narrower range"),
            ("lower maximum", number, number | {"max": 9}, "a.b takes a narrower range"),
            ("new range", {"type": "int"}, number, "a.b takes a narrower range"),
            ("sensitive", {"type": "string"}, {"type": "string", "sensitive": True}, "a.b is now sensitive"),
        ):
            with self.subTest(name):
                self.assertEqual(self.breaking(was, now), [want])

    def test_missing_section(self):
        self.assertEqual(settings_table.breaking({"a": {"settings": {"b": {"type": "int"}}}}, {}), ["a.b is gone"])

    def test_accepted(self):
        for name, was, now in (
            ("new setting", None, {"type": "int"}),
            ("wider enum", {"type": "string", "values": ["x"]}, {"type": "string", "values": ["x", "y"]}),
            ("enum dropped", {"type": "string", "values": ["x"]}, {"type": "string"}),
            ("wider range", {"type": "int", "min": 1, "max": 5}, {"type": "int", "min": 0}),
            ("known name dropped", {"type": "set", "known": ["x", "y"]}, {"type": "set", "known": ["y"]}),
            ("no longer sensitive", {"type": "string", "sensitive": True}, {"type": "string"}),
        ):
            with self.subTest(name):
                self.assertEqual(self.breaking(was, now), [])


class Sources(unittest.TestCase):
    def test_reads_config_and_ui_without_tests(self):
        entries = {
            "bazarr/app/config.py": "config",
            "frontend/src/a.tsx": "a",
            "frontend/src/a.test.tsx": "test",
            "frontend/src/a.css": "css",
            "libs/config.py": "other",
        }
        self.assertEqual(
            settings_table.sources((path, lambda text=text: text) for path, text in entries.items()),
            ("config", {"frontend/src/a.tsx": "a"}))


if __name__ == "__main__":
    unittest.main()
