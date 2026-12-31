"""Signed upload tests with no sockets, SDK credentials or external services."""

import json
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

from . import finish, save


class TestUploads(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.conn = self.enterContext(patch("http.client.HTTPSConnection")).return_value
        self.plain = self.enterContext(patch("http.client.HTTPConnection")).return_value
        self.conn.getresponse.return_value.status = 200
        self.plain.getresponse.return_value.status = 200
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.source = self.root / "nested" / "data.bin"
        self.source.parent.mkdir()
        self.source.write_bytes(b"\0abc\xff")
        self.file = {
            "name": "nested/data.bin",
            "uploadUrl": "https://bucket.example/object?X-Goog-Signature=fake%2Bkey",
        }
        self.info = dict(
            uploadHeaders=["Content-Type: application/octet-stream"], files=[self.file]
        )
        self.post = AsyncMock(return_value={"data": {"createRunFiles": self.info}})
        self.run = SimpleNamespace(
            entity="e",
            project="p",
            id="r",
            path="e/p/r",
            _http=SimpleNamespace(_host="api.example", post=self.post),
            config={"lr": 0.1},
            summary={"loss": 2.0},
        )

    async def test_file(self):
        names = await save(self.run, self.source, self.root)
        self.assertEqual(names, ["nested/data.bin"])
        path, request = self.post.await_args_list[0].args
        self.assertEqual(path, "/graphql")
        self.assertEqual(request["operationName"], "CreateRunFiles")
        self.assertIn("uploadHeaders", request["query"])
        self.assertEqual(
            request["variables"], dict(entity="e", project="p", run="r", files=names)
        )
        self.conn.request.assert_called_once_with(
            "PUT",
            "/object?X-Goog-Signature=fake%2Bkey",
            self.source.read_bytes(),
            {"content-type": "application/octet-stream"},
        )
        self.post.assert_awaited_with("/files/e/p/r/file_stream", {"uploaded": names})
        self.conn.close.assert_called_once()

    async def test_finish_by_name(self):
        self.run._http._host = "localhost"
        self.info["files"] = [
            dict(name=name, uploadUrl=f"http://127.0.0.1:5123/{name}")
            for name in ("wandb-summary.json", "config.yaml")
        ]
        await finish(self.run)
        bodies = {
            c.args[1]: json.loads(c.args[2]) for c in self.plain.request.call_args_list
        }
        self.assertEqual(
            bodies,
            {
                "/config.yaml": {"lr": {"value": 0.1}},
                "/wandb-summary.json": {"loss": 2.0},
            },
        )
        self.conn.request.assert_not_called()

    async def test_unsafe_paths(self):
        link = self.root / "link"
        link.symlink_to(self.source)
        for path in (self.root, self.root / "*", self.root / ".." / "escape", link):
            with self.assertRaises(ValueError):
                await save(self.run, path, self.root)
        with self.assertRaises(ValueError):
            await save(self.run, self.source, policy="live")
        self.post.assert_not_awaited()

    async def test_reject_destinations_and_headers(self):
        for url in (
            "http://127.0.0.1/object",
            "https://localhost/object?sig=fake",
            "https://store.example/object",
            "http://store.example/object?sig=fake",
            "https://user@store.example/object?sig=fake",
        ):
            self.file["uploadUrl"] = url
            with self.assertRaises(RuntimeError):
                await save(self.run, self.source)
        self.file["uploadUrl"] = "https://store.example/object?sig=fake"
        for headers in (
            ["Authorization: secret"],
            ["Host: other"],
            ["x-amz-test: value\nbad"],
        ):
            self.info["uploadHeaders"] = headers
            with self.assertRaises(RuntimeError):
                await save(self.run, self.source)
        self.info["uploadHeaders"] = []
        self.info["files"] *= 2
        with self.assertRaises(RuntimeError):
            await save(self.run, self.source)
        self.conn.request.assert_not_called()
        self.plain.request.assert_not_called()

    async def test_no_redirect_no_notification(self):
        self.conn.getresponse.return_value.status = 302
        with self.assertRaisesRegex(RuntimeError, "HTTP 302") as error:
            await save(self.run, self.source)
        self.assertNotIn("Signature", str(error.exception))
        self.conn.request.assert_called_once()
        self.post.assert_awaited_once()
