#!/usr/bin/env python3
"""Check the latest Audiobookshelf release for API inventory drift."""

from __future__ import annotations

import argparse
import io
import json
import os
import sys
import tarfile
import tempfile
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import asdict, dataclass
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

import diff_abs_api_inventory
import generate_abs_api_inventory

DEFAULT_REPOSITORY = "advplyr/audiobookshelf"
GITHUB_API_URL = "https://api.github.com"
USER_AGENT = "abs-mcp-api-drift-check"
MAX_ROUTER_BYTES = 1024 * 1024
ROUTER_SUFFIX = "server/routers/ApiRouter.js"


class DriftCheckError(RuntimeError):
    """Raised when the upstream drift check cannot complete."""


@dataclass(frozen=True)
class ReleaseSource:
    """Audiobookshelf release source used for inventory generation."""

    repository: str
    tag_name: str
    release_name: str
    release_url: str
    published_at: str
    commit_sha: str
    tarball_url: str

    @property
    def source_ref(self) -> str:
        """Return the inventory source reference."""

        return f"{self.tag_name}@{self.commit_sha}"


def parse_args() -> argparse.Namespace:
    """Parse CLI arguments."""

    parser = argparse.ArgumentParser(
        description="Compare the latest Audiobookshelf release API inventory to the committed baseline.",
    )
    parser.add_argument(
        "--repo",
        default=DEFAULT_REPOSITORY,
        help="GitHub repository in owner/name form.",
    )
    parser.add_argument(
        "--release-tag",
        help="Specific Audiobookshelf release tag to check instead of the latest release.",
    )
    parser.add_argument(
        "--baseline",
        type=Path,
        default=Path("docs/api-inventory/baseline/abs-api-inventory.json"),
        help="Committed baseline inventory JSON.",
    )
    parser.add_argument(
        "--output-dir",
        type=Path,
        help="Directory for generated inventory, diff, metadata, and issue body artifacts.",
    )
    parser.add_argument(
        "--github-api-url",
        default=GITHUB_API_URL,
        help="GitHub API base URL.",
    )
    parser.add_argument(
        "--fail-on-change",
        action="store_true",
        help="Exit 1 when the latest release inventory differs from baseline.",
    )
    return parser.parse_args()


def request_json(url: str, token: str = "") -> dict[str, Any]:
    """Request a GitHub JSON object without logging credentials."""

    headers = {
        "Accept": "application/vnd.github+json",
        "User-Agent": USER_AGENT,
        "X-GitHub-Api-Version": "2022-11-28",
    }
    if token:
        headers["Authorization"] = f"Bearer {token}"

    request = urllib.request.Request(url, headers=headers)
    try:
        with urllib.request.urlopen(request, timeout=30) as response:
            payload = json.load(response)
    except (urllib.error.URLError, TimeoutError, json.JSONDecodeError) as error:
        raise DriftCheckError(f"GitHub API request failed for {url}: {error}") from error

    if not isinstance(payload, dict):
        raise DriftCheckError(f"GitHub API response was not an object for {url}")
    return payload


def quoted_path_part(value: str) -> str:
    """Quote one GitHub API path part."""

    return urllib.parse.quote(value, safe="")


def release_api_url(api_url: str, repo: str, release_tag: str | None) -> str:
    """Return the release API URL for latest or one tag."""

    base = f"{api_url.rstrip('/')}/repos/{repo}/releases"
    if release_tag:
        return f"{base}/tags/{quoted_path_part(release_tag)}"
    return f"{base}/latest"


def resolve_tag_commit(api_url: str, repo: str, tag_name: str, token: str = "") -> str:
    """Resolve an annotated or lightweight Git tag to a commit SHA."""

    ref_url = f"{api_url.rstrip('/')}/repos/{repo}/git/refs/tags/{quoted_path_part(tag_name)}"
    ref_payload = request_json(ref_url, token)
    ref_object = ref_payload.get("object")
    if not isinstance(ref_object, dict):
        raise DriftCheckError(f"GitHub tag ref did not include an object for {tag_name}")

    object_type = ref_object.get("type")
    object_sha = ref_object.get("sha")
    if object_type == "commit" and isinstance(object_sha, str):
        return object_sha
    if object_type != "tag" or not isinstance(object_sha, str):
        raise DriftCheckError(f"GitHub tag {tag_name} did not resolve to a tag or commit object")

    tag_url = ref_object.get("url")
    if not isinstance(tag_url, str):
        raise DriftCheckError(f"GitHub annotated tag {tag_name} did not include an object URL")
    tag_payload = request_json(tag_url, token)
    target = tag_payload.get("object")
    if not isinstance(target, dict) or target.get("type") != "commit" or not isinstance(target.get("sha"), str):
        raise DriftCheckError(f"GitHub annotated tag {tag_name} did not resolve to a commit")
    return target["sha"]


def resolve_release_source(
    repo: str,
    release_tag: str | None,
    *,
    api_url: str = GITHUB_API_URL,
    token: str = "",
) -> ReleaseSource:
    """Resolve release metadata and the exact commit used for a source tarball."""

    release_url = release_api_url(api_url, repo, release_tag)
    release = request_json(release_url, token)
    tag_name = release.get("tag_name")
    if not isinstance(tag_name, str) or not tag_name:
        raise DriftCheckError("GitHub release response did not include tag_name")

    commit_sha = resolve_tag_commit(api_url, repo, tag_name, token)
    html_url = release.get("html_url") if isinstance(release.get("html_url"), str) else ""
    release_name = release.get("name") if isinstance(release.get("name"), str) else tag_name
    published_at = release.get("published_at") if isinstance(release.get("published_at"), str) else ""

    return ReleaseSource(
        repository=repo,
        tag_name=tag_name,
        release_name=release_name,
        release_url=html_url,
        published_at=published_at,
        commit_sha=commit_sha,
        tarball_url=f"https://codeload.github.com/{repo}/tar.gz/{commit_sha}",
    )


def download_bytes(url: str) -> bytes:
    """Download public bytes from a URL."""

    request = urllib.request.Request(url, headers={"User-Agent": USER_AGENT})
    try:
        with urllib.request.urlopen(request, timeout=60) as response:
            return response.read()
    except (urllib.error.URLError, TimeoutError) as error:
        raise DriftCheckError(f"download failed for {url}: {error}") from error


def extract_router_bytes(tarball_bytes: bytes) -> bytes:
    """Extract ApiRouter.js bytes from an Audiobookshelf source tarball."""

    try:
        with tarfile.open(fileobj=io.BytesIO(tarball_bytes), mode="r:gz") as archive:
            for member in archive.getmembers():
                normalized_name = member.name.removeprefix("./")
                if not member.isfile():
                    continue
                if normalized_name != ROUTER_SUFFIX and not normalized_name.endswith(f"/{ROUTER_SUFFIX}"):
                    continue
                extracted = archive.extractfile(member)
                if extracted is None:
                    continue
                router = extracted.read(MAX_ROUTER_BYTES + 1)
                if len(router) > MAX_ROUTER_BYTES:
                    raise DriftCheckError("ApiRouter.js exceeded the maximum expected size")
                return router
    except tarfile.TarError as error:
        raise DriftCheckError(f"could not read Audiobookshelf source tarball: {error}") from error

    raise DriftCheckError(f"could not find {ROUTER_SUFFIX} in Audiobookshelf source tarball")


def render_diff_section(title: str, rows: list[str]) -> list[str]:
    """Render one issue-body diff section."""

    lines = [f"### {title}"]
    if not rows:
        lines.append("none")
    else:
        lines.extend(f"- `{row}`" for row in rows)
    return lines


def render_issue_body(metadata: dict[str, Any], diff: dict[str, list[str]]) -> str:
    """Render a reusable GitHub issue body for API drift."""

    lines = [
        "## Audiobookshelf API drift detected",
        "",
        f"Latest upstream release: [{metadata['tag_name']}]({metadata['release_url']})",
        f"Release commit: `{metadata['commit_sha']}`",
        f"Published at: `{metadata['published_at']}`",
        f"Current baseline source ref: `{metadata['baseline_source_ref']}`",
        f"Checked at: `{metadata['checked_at']}`",
        "",
        "### Review checklist",
        "",
        "- [ ] Review the inventory diff and classify added, removed, auth, request-schema, and response-schema changes.",
        "- [ ] Update the typed ABS client, MCP schemas, docs, and tests for any mapped endpoint changes.",
        "- [ ] Decide whether new endpoints should become MCP tools, resources, prompts, or remain deferred.",
        "- [ ] Validate behavior against the pinned and latest Docker ABS fixture images; update the pinned image tag in CI and the fixture compose file after successful validation.",
        "- [ ] Update `docs/api-inventory/baseline/abs-api-inventory.json` after the review is complete.",
        "",
        "### Inventory diff summary",
        "",
    ]
    for title, key in [
        ("Added routes", "added"),
        ("Removed routes", "removed"),
        ("Changed routes", "changed"),
    ]:
        lines.extend(render_diff_section(title, diff[key]))
        lines.append("")

    lines.extend(
        [
            "Generated artifacts are attached to the workflow run. This issue is updated by the `ABS API Drift` workflow instead of creating duplicate open issues.",
        ],
    )
    return "\n".join(lines) + "\n"


def write_outputs(
    output_dir: Path,
    release: ReleaseSource,
    baseline_source_ref: str,
    router_bytes: bytes,
    inventory: dict[str, Any],
    diff: dict[str, list[str]],
) -> dict[str, Any]:
    """Write generated inventory, diff, metadata, and issue artifacts."""

    output_dir.mkdir(parents=True, exist_ok=True)
    router_path = output_dir / "ApiRouter.js"
    inventory_json_path = output_dir / "abs-api-inventory.json"
    inventory_md_path = output_dir / "abs-api-inventory.md"
    diff_path = output_dir / "diff.md"
    issue_path = output_dir / "issue-body.md"
    metadata_path = output_dir / "metadata.json"

    router_path.write_bytes(router_bytes)
    generate_abs_api_inventory.write_json(inventory_json_path, inventory)
    generate_abs_api_inventory.write_markdown(inventory_md_path, inventory)
    diff_markdown = diff_abs_api_inventory.format_diff(diff) + "\n"
    diff_path.write_text(diff_markdown, encoding="utf-8")

    metadata: dict[str, Any] = {
        **asdict(release),
        "source_ref": release.source_ref,
        "baseline_source_ref": baseline_source_ref,
        "checked_at": datetime.now(UTC).isoformat(),
        "drift": any(diff.values()),
        "added_count": len(diff["added"]),
        "removed_count": len(diff["removed"]),
        "changed_count": len(diff["changed"]),
    }
    metadata_path.write_text(json.dumps(metadata, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    issue_path.write_text(render_issue_body(metadata, diff), encoding="utf-8")
    return metadata


def inventory_source_ref(inventory: dict[str, Any]) -> str:
    """Return the source ref recorded in an inventory."""

    source = inventory.get("source")
    if not isinstance(source, dict):
        return "unknown"
    source_ref = source.get("source_ref")
    return source_ref if isinstance(source_ref, str) else "unknown"


def main() -> int:
    """Run the release drift check."""

    args = parse_args()
    token = os.environ.get("GITHUB_TOKEN", "") or os.environ.get("GH_TOKEN", "")
    output_dir = args.output_dir or Path(tempfile.mkdtemp(prefix="abs-api-drift-"))

    release = resolve_release_source(
        args.repo,
        args.release_tag,
        api_url=args.github_api_url,
        token=token,
    )
    router_bytes = extract_router_bytes(download_bytes(release.tarball_url))

    router_path = output_dir / "ApiRouter.js"
    output_dir.mkdir(parents=True, exist_ok=True)
    router_path.write_bytes(router_bytes)
    inventory = generate_abs_api_inventory.build_inventory(router_path, release.source_ref)

    baseline_inventory = diff_abs_api_inventory.load_inventory(args.baseline)
    baseline_routes = diff_abs_api_inventory.route_map(baseline_inventory)
    generated_routes = diff_abs_api_inventory.route_map(inventory)
    diff = diff_abs_api_inventory.diff_inventories(baseline_routes, generated_routes)
    metadata = write_outputs(
        output_dir,
        release,
        inventory_source_ref(baseline_inventory),
        router_bytes,
        inventory,
        diff,
    )

    print(f"Latest Audiobookshelf release: {release.tag_name} ({release.commit_sha})")
    print(f"Baseline source ref: {metadata['baseline_source_ref']}")
    print(f"Inventory diff: +{len(diff['added'])} added, -{len(diff['removed'])} removed, ~{len(diff['changed'])} changed")
    print(f"Artifacts: {output_dir}")
    if metadata["drift"]:
        print("Audiobookshelf API inventory drift detected")
        if args.fail_on_change:
            return 1
    else:
        print("Audiobookshelf API inventory matches the committed baseline")
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except DriftCheckError as error:
        print(f"ABS release drift check error: {error}", file=sys.stderr)
        raise SystemExit(2) from error
    except Exception as error:
        print(f"unexpected ABS release drift check error: {error}", file=sys.stderr)
        raise SystemExit(2) from error
