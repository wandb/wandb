from __future__ import annotations

import ast
import inspect
import os
import re
import textwrap
from collections.abc import Callable, Generator
from typing import TYPE_CHECKING

from pytest import fixture
from wandb import Api
from wandb.apis.public import Registry, Team, User

if TYPE_CHECKING:
    from tests.system_tests.backend_fixtures import BackendFixtureFactory


@fixture(scope="module")
def user(
    module_mocker, backend_fixture_factory: BackendFixtureFactory
) -> Generator[str]:
    """Module-scoped admin user that overrides the default user fixture.

    `Api.user()`, which the examples call, only works for admins.
    """
    username = backend_fixture_factory.make_user(admin=True)
    module_mocker.patch.dict(
        os.environ,
        {
            "WANDB_API_KEY": username,
            "WANDB_ENTITY": username,
            "WANDB_USERNAME": username,
        },
    )
    yield username


@fixture
def new_users(backend_fixture_factory: BackendFixtureFactory, api: Api) -> list[User]:
    """Two new non-admin users, to stand in for "some-user" and "other-user"."""
    users = [api.user(backend_fixture_factory.make_user()) for _ in range(2)]
    assert None not in users
    return users


@fixture
def new_team(user: str, api: Api, worker_id: str) -> Team:
    """A new team, to stand in for the examples' team placeholder."""
    from tests.system_tests.backend_fixtures import random_string

    return api.create_team(
        f"test-team-{random_string()}-{worker_id}", admin_username=user
    )


def run_docstring_example(method: Callable, placeholders: dict[str, str]) -> None:
    """Run the ```python example in `method`'s docstring, with placeholders replaced.

    Only string literals are replaced, and every placeholder must appear in the
    example, so the test fails if the docstring changes.
    """
    (src,) = re.findall(r"```python\n(.*?)```", inspect.getdoc(method), re.DOTALL)
    tree = ast.parse(textwrap.dedent(src))

    unused = set(placeholders)
    for node in ast.walk(tree):
        if isinstance(node, ast.Constant) and node.value in placeholders:
            unused.discard(node.value)
            node.value = placeholders[node.value]
    assert not unused, f"Example no longer uses placeholders: {sorted(unused)}"

    # Runs the docstring example in this process, as a user's script would run
    code = compile(tree, f"<{method.__qualname__} docstring>", "exec")
    exec(code, {})


def member_ids(registry: Registry) -> tuple[set[str], set[str]]:
    """The (user IDs, team IDs) of the registry's current members."""
    return (
        {m.user.id for m in registry.user_members()},
        {m.team.id for m in registry.team_members()},
    )


def test_add_members_docstring_example(
    registry: Registry, org: str, new_users: list[User], new_team: Team
):
    user1, user2 = new_users

    # Run the add_members example from the docstring.
    run_docstring_example(
        Registry.add_members,
        {
            "my-registry": registry.name,
            "my-org": org,
            "some-user": user1.username,
            "other-user": user2.username,
            "my-team": new_team.name,
        },
    )

    user_ids, team_ids = member_ids(registry)
    assert {user1.id, user2.id} <= user_ids
    assert new_team.id in team_ids


def test_remove_members_docstring_example(
    registry: Registry, org: str, new_users: list[User], new_team: Team
):
    user1, user2 = new_users
    names = {
        "my-registry": registry.name,
        "my-org": org,
        "some-user": user1.username,
        "other-user": user2.username,
    }

    # Arrange with the add_members example from the docstring, so there are members to remove.
    run_docstring_example(Registry.add_members, {**names, "my-team": new_team.name})
    user_ids, team_ids = member_ids(registry)
    assert {user1.id, user2.id} <= user_ids
    assert new_team.id in team_ids

    # Run the remove_members example from the docstring.
    run_docstring_example(Registry.remove_members, {**names, "old-team": new_team.name})
    user_ids, team_ids = member_ids(registry)
    assert {user1.id, user2.id}.isdisjoint(user_ids)
    assert new_team.id not in team_ids
