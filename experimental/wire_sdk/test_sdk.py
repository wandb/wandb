"""Drive the asynchronous client against a fresh in-memory loopback server."""

import asyncio
import unittest

from experimental import wire_sdk as wb

from .backend import Backend


class TestSDK(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.server = self.enterContext(Backend())
        self.client = await wb.login(
            key="a" * 40, base_url=self.server.url, verify=True
        )

    async def start(self, **kwargs):
        return await self.client.init(project="p", entity="test", id="r", **kwargs)

    async def test_login(self):
        path, body = self.server.requests[0]
        self.assertEqual(path, "/graphql")
        self.assertIn("Viewer", body["query"])
        before = len(self.server.requests)
        await wb.login(key="a" * 40, base_url=self.server.url, verify=False)
        self.assertEqual(len(self.server.requests), before)

    async def test_concurrent_logs(self):
        async with await self.start() as run:
            await asyncio.gather(*(run.log({"i": i}) for i in range(20)))
            self.assertEqual(run.step, 20)
        rows = self.server.history(run.id)
        self.assertEqual(list(rows), list(range(20)))
        self.assertEqual([row["_step"] for row in rows.values()], list(range(20)))
        self.assertCountEqual([row["i"] for row in rows.values()], range(20))
        self.assertTrue(self.server.completed(run.id))

    async def test_resume_after_sparse_steps(self):
        async with await self.start(resume="allow", config={"seed": 3}) as run:
            self.assertFalse(run.resumed)
            await run.log({"a": 1}, step=15)
            await run.log({"b": 2}, step=15)
        async with await self.start(resume="must") as resumed:
            self.assertTrue(resumed.resumed)
            self.assertEqual(resumed.step, 16)
            self.assertEqual(resumed.config["seed"], 3)
            self.assertEqual(resumed.summary["a"], 1)
            await resumed.log({"a": 4})
        rows = self.server.history("r")
        self.assertEqual(list(rows), [0, 1])
        self.assertEqual((rows[0]["_step"], rows[0]["b"]), (15, 2))
        self.assertEqual((rows[1]["_step"], rows[1]["a"]), (16, 4))

    async def test_resume_conflicts(self):
        with self.assertRaises(ValueError):
            await self.start(resume="must")
        self.assertNotIn("r", self.server.runs)
        async with await self.start(resume="never") as run:
            await run.log({"original": 1})
        with self.assertRaises(ValueError):
            await self.start(resume="never")
        self.assertEqual(self.server.history("r")[0]["original"], 1)

    async def test_shared_writer(self):
        async with await self.start(mode="shared", update_finish_state=False) as run:
            with self.assertRaises(ValueError):
                _ = run.step
            await run.log({"a": 1}, commit=False)
            await run.log({"b": 2}, step=10)
            await run.log({"c": 3}, step=1, commit=False)
        rows = self.server.history("r")
        self.assertEqual(list(rows), [0, 1])
        self.assertEqual((rows[0]["a"], rows[0]["b"], rows[1]["c"]), (1, 2, 3))
        for row in rows.values():
            self.assertNotIn("_step", row)
        self.assertFalse(self.server.completed("r"))

    async def test_updates_and_explicit_exit(self):
        run = await self.start(config={"size": 12})
        await run.config.update({"seed": 7})
        await run.log({"loss": 0.3})
        await run.summary.update({"best": 0.2})
        await run.update(name="demo", tags=["tag"], notes="example")
        await run.mark_preempting()
        await run.finish(exit_code=7)
        metadata = self.server.runs["r"]
        self.assertEqual(metadata["displayName"], "demo")
        self.assertEqual(metadata["tags"], ["tag"])
        self.assertEqual(metadata["notes"], "example")
        self.assertEqual(self.server.config("r"), {"size": 12, "seed": 7})
        self.assertEqual(self.server.summary("r")["best"], 0.2)
        self.assertEqual(self.server.summary("r")["loss"], 0.3)
        self.assertTrue(self.server.was_ever_preempting("r"))
        self.assertEqual(self.server.exit_code("r"), 7)

    async def test_exception_flushes_once(self):
        with self.assertRaisesRegex(RuntimeError, "training failed"):
            async with await self.start() as run:
                await run.log({"tail": 1}, commit=False)
                raise RuntimeError("training failed")
        self.assertEqual(self.server.exit_code("r"), 1)
        before = len(self.server.requests)
        with self.assertRaises(RuntimeError):
            await run.log({"late": 2})
        self.assertEqual(len(self.server.requests), before)
        self.assertEqual(self.server.history("r")[0]["tail"], 1)
