#!/usr/bin/env python3
"""Compare two generated Audiobookshelf API inventory files."""

from __future__ import annotations

import argparse
import json
from pathlib import Path
from typing import Any


RouteMap = dict[tuple[str, str], dict[str, Any]]


def parse_args() -> argparse.Namespace:
    """Parse CLI arguments."""

    parser = argparse.ArgumentParser(description="Diff Audiobookshelf API inventories.")
    parser.add_argument(
        "--baseline",
        type=Path,
        default=Path("docs/api-inventory/baseline/abs-api-inventory.json"),
        help="Baseline inventory JSON.",
    )
    parser.add_argument(
        "--generated",
        type=Path,
        default=Path("docs/api-inventory/generated/abs-api-inventory.json"),
        help="Generated inventory JSON.",
    )
    parser.add_argument(
        "--fail-on-change",
        action="store_true",
        help="Exit with status 1 when route changes are detected.",
    )
    return parser.parse_args()


def load_inventory(path: Path) -> dict[str, Any]:
    """Load an inventory JSON file."""

    with path.open(encoding="utf-8") as inventory_file:
        data = json.load(inventory_file)
    if not isinstance(data, dict):
        raise TypeError(f"inventory must be a JSON object: {path}")
    return data


def route_map(inventory: dict[str, Any]) -> RouteMap:
    """Index inventory routes by method and path."""

    routes = inventory.get("routes")
    if not isinstance(routes, list):
        raise TypeError("inventory routes must be a list")

    indexed: RouteMap = {}
    for route in routes:
        if not isinstance(route, dict):
            raise TypeError("route must be an object")
        method = route.get("method")
        path = route.get("path")
        if not isinstance(method, str) or not isinstance(path, str):
            raise TypeError("route method and path must be strings")
        indexed[(method, path)] = route
    return indexed


def changed_fields(before: dict[str, Any], after: dict[str, Any]) -> list[str]:
    """Return route fields that changed in a meaningful way."""

    fields = [
        "group",
        "handler_controller",
        "handler_method",
        "middleware",
        "mutates",
        "admin_likely",
    ]
    return [field for field in fields if before.get(field) != after.get(field)]


def route_label(route_key: tuple[str, str]) -> str:
    """Format a route key for output."""

    method, path = route_key
    return f"{method} {path}"


def format_diff(diff: dict[str, list[str]]) -> str:
    """Format an inventory diff as Markdown."""

    lines = ["# Audiobookshelf API Inventory Diff"]
    for title, key in [
        ("Added Routes", "added"),
        ("Removed Routes", "removed"),
        ("Changed Routes", "changed"),
    ]:
        rows = diff[key]
        lines.append(f"\n## {title}")
        if not rows:
            lines.append("none")
        else:
            lines.extend(f"- {row}" for row in rows)

    change_count = sum(len(rows) for rows in diff.values())
    lines.append(f"\nTotal changes: {change_count}")
    return "\n".join(lines)


def diff_inventories(
    baseline: RouteMap,
    generated: RouteMap,
) -> dict[str, list[str]]:
    """Compare indexed inventories and return added, removed, and changed routes."""

    baseline_keys = set(baseline)
    generated_keys = set(generated)

    added = sorted(generated_keys - baseline_keys)
    removed = sorted(baseline_keys - generated_keys)
    changed: list[str] = []

    for key in sorted(baseline_keys & generated_keys):
        fields = changed_fields(baseline[key], generated[key])
        if fields:
            changed.append(f"{route_label(key)} ({', '.join(fields)})")

    return {
        "added": [route_label(key) for key in added],
        "removed": [route_label(key) for key in removed],
        "changed": changed,
    }


def main() -> None:
    """Run the inventory diff."""

    args = parse_args()
    baseline = route_map(load_inventory(args.baseline))
    generated = route_map(load_inventory(args.generated))
    diff = diff_inventories(baseline, generated)

    print(format_diff(diff))

    change_count = sum(len(rows) for rows in diff.values())
    if args.fail_on_change and change_count:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
