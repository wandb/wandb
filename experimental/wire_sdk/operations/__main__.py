"""Print exact operation selectors, request bodies or compilation coverage."""

import argparse
import json
import sys

from . import payload, selectors, signature


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("list").add_argument("name", nargs="?")
    request = commands.add_parser("request")
    request.add_argument("selector")
    request.add_argument("variables", type=json.loads, nargs="?", default={})
    commands.add_parser("build")
    commands.add_parser("check")
    args = parser.parse_args()
    if args.command == "list":
        result = {key: signature(key) for key in selectors(args.name)}
    elif args.command == "request":
        try:
            result = payload(args.selector, args.variables)
        except (TypeError, ValueError) as error:
            parser.error(str(error))
    else:
        from .compiler import build

        result = build(write=args.command == "build")
    sys.stdout.write(json.dumps(result, indent=2, allow_nan=False) + "\n")


if __name__ == "__main__":
    main()
