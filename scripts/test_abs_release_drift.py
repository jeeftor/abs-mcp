"""Tests for the Audiobookshelf release drift checker."""

from __future__ import annotations

import io
import sys
import tarfile
import unittest
from pathlib import Path
from unittest.mock import patch

SCRIPT_DIR = Path(__file__).resolve().parent
sys.path.insert(0, str(SCRIPT_DIR))

import check_abs_release_drift


class TarballExtractionTests(unittest.TestCase):
    """Verify safe in-memory extraction of ApiRouter.js."""

    def test_extract_router_bytes_reads_prefixed_source_tarball(self) -> None:
        router = b"class ApiRouter {}\n"
        tarball = make_tarball("audiobookshelf-2.39.0/server/routers/ApiRouter.js", router)

        self.assertEqual(check_abs_release_drift.extract_router_bytes(tarball), router)

    def test_extract_router_bytes_rejects_tarball_without_router(self) -> None:
        tarball = make_tarball("audiobookshelf-2.39.0/README.md", b"readme\n")

        with self.assertRaisesRegex(check_abs_release_drift.DriftCheckError, "ApiRouter"):
            check_abs_release_drift.extract_router_bytes(tarball)


class ReleaseResolutionTests(unittest.TestCase):
    """Verify release tag resolution without network access."""

    def test_resolve_release_source_dereferences_annotated_tag(self) -> None:
        api_url = "https://api.example.test"
        release_url = f"{api_url}/repos/advplyr/audiobookshelf/releases/tags/v2.39.0"
        ref_url = f"{api_url}/repos/advplyr/audiobookshelf/git/refs/tags/v2.39.0"
        tag_object_url = f"{api_url}/repos/advplyr/audiobookshelf/git/tags/tag-sha"
        responses = {
            release_url: {
                "tag_name": "v2.39.0",
                "name": "v2.39.0",
                "html_url": "https://github.com/advplyr/audiobookshelf/releases/tag/v2.39.0",
                "published_at": "2026-12-13T00:04:34Z",
            },
            ref_url: {
                "object": {
                    "type": "tag",
                    "sha": "tag-sha",
                    "url": tag_object_url,
                },
            },
            tag_object_url: {
                "object": {
                    "type": "commit",
                    "sha": "commit-sha",
                },
            },
        }

        def fake_request_json(url: str, token: str = "") -> dict[str, object]:
            self.assertEqual(token, "test-token")
            return responses[url]

        with patch.object(check_abs_release_drift, "request_json", side_effect=fake_request_json):
            release = check_abs_release_drift.resolve_release_source(
                "advplyr/audiobookshelf",
                "v2.39.0",
                api_url=api_url,
                token="test-token",
            )

        self.assertEqual(release.tag_name, "v2.39.0")
        self.assertEqual(release.commit_sha, "commit-sha")
        self.assertEqual(release.source_ref, "v2.39.0@commit-sha")
        self.assertEqual(
            release.tarball_url,
            "https://codeload.github.com/advplyr/audiobookshelf/tar.gz/commit-sha",
        )


class IssueBodyTests(unittest.TestCase):
    """Verify reusable issue content for drift automation."""

    def test_render_issue_body_includes_release_metadata_and_diff(self) -> None:
        metadata = {
            "tag_name": "v2.39.0",
            "release_url": "https://github.com/advplyr/audiobookshelf/releases/tag/v2.39.0",
            "commit_sha": "commit-sha",
            "published_at": "2026-12-13T00:04:34Z",
            "baseline_source_ref": "baseline-sha",
            "checked_at": "2026-12-20T00:00:00+00:00",
        }
        diff = {
            "added": ["GET /me/bookmarks"],
            "removed": [],
            "changed": ["POST /upload (middleware)"],
        }

        body = check_abs_release_drift.render_issue_body(metadata, diff)

        self.assertIn("Audiobookshelf API drift detected", body)
        self.assertIn("v2.39.0", body)
        self.assertIn("baseline-sha", body)
        self.assertIn("`GET /me/bookmarks`", body)
        self.assertIn("`POST /upload (middleware)`", body)
        self.assertIn("Review checklist", body)
        self.assertIn("pinned and latest Docker ABS fixture images", body)


def make_tarball(name: str, content: bytes) -> bytes:
    """Build one-file gzip tar archive bytes."""

    output = io.BytesIO()
    with tarfile.open(fileobj=output, mode="w:gz") as archive:
        info = tarfile.TarInfo(name)
        info.size = len(content)
        archive.addfile(info, io.BytesIO(content))
    return output.getvalue()


if __name__ == "__main__":
    unittest.main()
