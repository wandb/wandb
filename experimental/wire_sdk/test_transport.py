"""Exercise the transport with in-memory connections only."""

import json
import os
import unittest
import uuid
from unittest.mock import patch

from experimental.wire_sdk import login
from experimental.wire_sdk.transport import Transport


class TestTransport(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.https = self.enterContext(patch("http.client.HTTPSConnection"))
        self.http = self.enterContext(patch("http.client.HTTPConnection"))
        self.conn = self.https.return_value
        self.response = self.conn.getresponse.return_value
        self.response.status = 200
        self.response.read.return_value = b'{"data":{"viewer":{}}}'

    async def test_shared_headers_and_envelope(self):
        client = Transport("https://example.com/api/", "fake", shared=True)
        payload = {"query": "query Viewer { viewer { id } }"}
        result = await client.post("/graphql", payload)
        self.assertEqual(result, {"data": {"viewer": {}}})
        method, path, body, headers = self.conn.request.call_args.args
        self.assertEqual(
            (method, path, json.loads(body)), ("POST", "/api/graphql", payload)
        )
        self.assertEqual(headers["Authorization"], "Basic YXBpOmZha2U=")
        self.assertEqual(headers["X-WANDB-USE-ASYNC-FILESTREAM"], "true")
        writer = headers["X-WANDB-CLIENT-ID"]
        self.assertEqual(uuid.UUID(writer).version, 7)
        self.response.read.return_value = b"{}"
        await client.post("/files/team/project/run/file_stream", {})
        headers = self.conn.request.call_args.args[-1]
        self.assertEqual(headers["X-WANDB-ASYNC-CLIENT-ID"], writer)
        self.assertNotIn("X-WANDB-CLIENT-ID", headers)
        self.assertEqual(self.conn.close.call_count, 2)

    async def test_origin(self):
        for url in ("http://example.com", "https://me@example.com", "file:///tmp"):
            with self.subTest(url=url), self.assertRaises(ValueError):
                Transport(url, "fake")
        plain = self.http.return_value
        plain.getresponse.return_value.status = 200
        plain.getresponse.return_value.read.return_value = b"{}"
        for host in ("localhost", "127.0.0.1", "[::1]"):
            client = Transport(f"http://{host}:8080", "fake")
            with self.assertRaises(ValueError):
                await client.post("//example.com", {})
            await client.post("/file_stream", {})
            self.assertNotIn(
                "X-WANDB-USE-ASYNC-FILESTREAM", plain.request.call_args.args[-1]
            )
        self.assertEqual(plain.request.call_count, 3)

    async def test_custom_origin_needs_explicit_key(self):
        with patch.dict(
            os.environ, WANDB_BASE_URL="https://example.com", WANDB_API_KEY="a" * 40
        ):
            with self.assertRaises(ValueError):
                await login()
        self.conn.request.assert_not_called()

    async def test_redirect_and_errors_do_not_expose_response(self):
        client = Transport("https://example.com", "secret")
        for status, body in [
            (302, b"secret"),
            (401, b"secret"),
            (200, b"secret"),
            (200, b"[]"),
            (200, b'{"data":null}'),
            (200, b'{"data":{},"errors":[{"message":"secret"}]}'),
        ]:
            self.response.status = status
            self.response.read.return_value = body
            self.conn.reset_mock()
            with self.subTest(status=status, body=body):
                with self.assertRaises(RuntimeError) as error:
                    await client.post("/graphql", {})
                self.assertNotIn("secret", str(error.exception))
                self.conn.request.assert_called_once()
                self.conn.close.assert_called_once()
