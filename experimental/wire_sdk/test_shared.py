"""Exercise two independent shared writers against the loopback receiver."""

import asyncio
import unittest
from uuid import UUID

from experimental import wire_sdk as wb

from .backend import Backend


class TestSharedWriters(unittest.IsolatedAsyncioTestCase):
    async def test_independent_offsets_and_primary_finish(self):
        server = self.enterContext(Backend())

        async def start(primary):
            client = await wb.login(key="a" * 40, base_url=server.url, verify=False)
            return await client.init(
                entity="test",
                project="shared",
                id="same",
                mode="shared",
                update_finish_state=primary,
                batch_size=2,
            )

        async def write(run, rank):
            for i in range(5):
                await run.log({"rank": rank, "batch": i})

        primary, worker = await asyncio.gather(start(True), start(False))
        await asyncio.gather(write(primary, 0), write(worker, 1))
        await primary.finish(exit_code=7)
        self.assertTrue(server.completed("same"))
        # The worker's last unbatched row arrives after the primary exits.
        await worker.finish()
        self.assertTrue(server.completed("same"))
        self.assertEqual(server.exit_code("same"), 7)

        writers = server.writer_offsets("same")
        rows = server.history("same")
        self.assertEqual(len(writers), 2)
        self.assertEqual(list(rows), list(range(10)))
        self.assertEqual({row["rank"] for row in rows.values()}, {0, 1})
        for writer, mapping in writers.items():
            self.assertEqual(UUID(writer).version, 7)
            self.assertEqual(list(mapping), list(range(5)))
            local = [rows[i] for i in mapping.values()]
            self.assertEqual(len({row["rank"] for row in local}), 1)
            self.assertEqual([row["batch"] for row in local], list(range(5)))
            self.assertFalse(any("_step" in row for row in local))
