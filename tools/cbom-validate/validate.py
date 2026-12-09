#!/usr/bin/env python3
"""Validate a CycloneDX 1.6 JSON document against the published schema.

Used by CI on the golden CBOM that `avuruobs crypto inventory -o cyclonedx`
produces, so the format the docs promise is the format the command writes.
The CLI itself stays dependency-free: this is a check, not a build input.

    pip install jsonschema==4.26.0   # in a venv; the version CI pins
    tools/cbom-validate/validate.py clients/cli/internal/cryptoinv/testdata/golden.cdx.json
"""
import json
import sys
import urllib.request

from jsonschema import Draft7Validator
from referencing import Registry, Resource
from referencing.jsonschema import DRAFT7

# Pinned to the specification's 1.6 tag: a schema that moves under the test is
# a test that fails for someone else's change.
BASE = "https://raw.githubusercontent.com/CycloneDX/specification/1.6/schema/"
REFERENCED = ("spdx.schema.json", "jsf-0.82.schema.json")


def fetch(name):
    with urllib.request.urlopen(BASE + name, timeout=30) as resp:
        return json.load(resp)


def main(paths):
    if not paths:
        print(__doc__, file=sys.stderr)
        return 2
    schema = fetch("bom-1.6.schema.json")
    registry = Registry()
    for name in REFERENCED:
        resource = Resource.from_contents(fetch(name), default_specification=DRAFT7)
        registry = registry.with_resource(name, resource)
        registry = registry.with_resource("http://cyclonedx.org/schema/" + name, resource)
    validator = Draft7Validator(schema, registry=registry)
    failed = False
    for path in paths:
        with open(path, encoding="utf-8") as fh:
            document = json.load(fh)
        errors = sorted(validator.iter_errors(document), key=lambda e: list(e.path))
        for err in errors:
            failed = True
            where = "/".join(str(p) for p in err.path) or "(root)"
            print(f"{path}: {where}: {err.message}", file=sys.stderr)
        if not errors:
            print(f"{path}: valid CycloneDX 1.6 ({len(document.get('components', []))} components)")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
