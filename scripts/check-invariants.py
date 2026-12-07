"""Exhaustively check the finite persistence and redirect models in docs/INVARIANTS.md."""

from collections import deque
from dataclasses import dataclass, replace
from itertools import permutations, product


IDS = (0, 1)
VALUES = (0, 1)
MISSING = -1
ORDERS = [order for length in range(len(IDS) + 1) for order in permutations(IDS, length)]


@dataclass(frozen=True)
class State:
    rows: tuple[int, ...] = (0, 0)
    published: tuple[int, ...] = (0, 0)
    tab_ids: tuple[int, ...] = ()
    tab_data: tuple[int, ...] = (MISSING, MISSING)
    bodies: tuple[tuple[int, int], ...] = ()
    summaries: tuple[tuple[int, int], ...] = ()
    limit: int = 2


def delta(old, order, patch):
    if len(set(order)) != len(order) or not patch.keys() <= set(order):
        return None
    result = tuple(patch.get(key, old[key]) if key in order else MISSING for key in IDS)
    if any(result[key] == MISSING for key in order):
        return None
    return result


def successors(state):
    yield state  # Rejected mutation or failed commit.
    for key, value in product(IDS, VALUES):
        changed = list(state.rows)
        changed[key] = value
        committed = tuple(changed)
        assert all(committed[other] == state.rows[other] for other in IDS if other != key)
        yield replace(state, rows=committed, published=committed)
        bodies = (*state.bodies, (key, value))[-state.limit :]
        yield replace(state, bodies=bodies, summaries=bodies)
    for limit in (1, 2):
        yield replace(state, limit=limit, bodies=state.bodies[-limit :],
                      summaries=state.summaries[-limit :])
    yield replace(state, bodies=(), summaries=())
    for key in IDS:
        matches = [i for i, row in enumerate(state.bodies) if row[0] == key]
        if matches:
            latest = matches[-1]
            bodies = state.bodies[:latest] + state.bodies[latest + 1 :]
            yield replace(state, bodies=bodies, summaries=bodies)
    for order in [*ORDERS, (0, 0)]:
        for a, b in product((MISSING, *VALUES), repeat=2):
            patch = {key: value for key, value in enumerate((a, b)) if value != MISSING}
            result = delta(state.tab_data, order, patch)
            if result is not None:
                for key in order:
                    assert result[key] == patch.get(key, state.tab_data[key])
                yield replace(state, tab_ids=order, tab_data=result)
            else:
                yield state


def check_persistence():
    pending = deque([State()])
    visited = set(pending)
    transitions = 0
    while pending:
        state = pending.popleft()
        assert state.rows == state.published
        assert state.bodies == state.summaries and len(state.bodies) <= state.limit
        assert set(state.tab_ids) == {key for key in IDS if state.tab_data[key] != MISSING}
        for next_state in successors(state):
            transitions += 1
            if next_state not in visited:
                visited.add(next_state)
                pending.append(next_state)
    return len(visited), transitions


def check_redirect_policy():
    origins = list(product(("http", "https"), ("a", "b"), (80, 443, 8443)))
    for source, target in product(origins, repeat=2):
        upgrade = source[0] == "http" and target[0] == "https" and source[1] == target[1]
        cookies_allowed = source == target or upgrade
        headers_allowed = source == target
        if source[1] != target[1] or (source[0], target[0]) == ("https", "http"):
            assert not cookies_allowed
        if source != target:
            assert not headers_allowed
        if upgrade:
            assert cookies_allowed and not headers_allowed
    return len(origins) ** 2


if __name__ == "__main__":
    states, transitions = check_persistence()
    origins = check_redirect_policy()
    print(f"Checked {states} reachable states, {transitions} transitions, {origins} origin pairs.")
