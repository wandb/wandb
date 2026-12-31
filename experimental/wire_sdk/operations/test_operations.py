"""Runtime tests work without the optional source compiler."""

import importlib.util
import json
import unittest
from pathlib import Path

from . import payload, selectors, signature


class TestRequests(unittest.TestCase):
    def test_exact_captured_documents(self):
        docs = json.loads((Path(__file__).parents[1] / "traces.json").read_bytes())[
            "docs"
        ]
        for name in ("Viewer", "RunResumeStatus", "UpsertBucket"):
            selector = "UpsertBucket@go" if name == "UpsertBucket" else name
            variables = {} if name == "Viewer" else {"name": "example"}
            self.assertEqual(
                payload(selector, variables),
                {
                    "operationName": name,
                    "query": docs[name],
                    "variables": variables,
                },
            )

    def test_explicit_variant(self):
        self.assertEqual(len(selectors("UpsertBucket")), 4)
        for key in ("UpsertBucket", "UpsertBucket@py", "viewer", "Viewer { injected }"):
            with self.assertRaises(ValueError):
                payload(key, {})
        self.assertEqual(signature("RunFiles")["fileLimit"], "Int=50")
        self.assertEqual(signature("RunFiles")["fileNames"], "[String]=[]")
        self.assertEqual(len(selectors("UseArtifact")), 5)
        self.assertEqual(len(selectors("UpsertSweep")), 6)

    def test_variable_boundaries(self):
        for values in ({}, {"name": None}, {"foo": 0}):
            with self.assertRaises(ValueError):
                payload("RunResumeStatus", values)
        name = '" } mutation unrelated {'
        body = payload("RunResumeStatus", {"name": name})
        self.assertNotIn(name, body["query"])
        self.assertEqual(body["variables"]["name"], name)


@unittest.skipUnless(
    importlib.util.find_spec("graphql"), "compiler requires graphql-core"
)
class TestCompiler(unittest.TestCase):
    def test_all_documents_round_trip(self):
        from .compiler import _index, build

        result = build()
        self.assertFalse(result["unsupported"])
        self.assertFalse(result["graphql_sources"]["missing_signatures"])
        self.assertFalse(result["graphql_sources"]["different_ignoring_typename"])
        _, source, _, _ = _index()
        for name, variants in source.items():
            documents = []
            for key in selectors(name):
                variables = dict.fromkeys(signature(key), "example")
                documents.append(payload(key, variables)["query"])
            self.assertCountEqual(documents, variants.keys())

    def test_invalid_documents_rejected(self):
        from .compiler import _definitions
        from .extract import candidates

        dynamic = 'query = f"query RunFiles {{ {arbitrary_call()} }}"'
        self.assertEqual(list(candidates("module.py", dynamic)), [(1, "RunFiles", [])])

        for query in (
            "query A { x { ...Missing } }",
            "query A { x { ...F } } fragment F on X { ...F }",
            "query A { x(value: $undeclared) }",
            "query A { x } query B { y }",
        ):
            with self.assertRaises(ValueError):
                _definitions(query)
