import json

import pytest

from rootline.evals.score import DEV, Answer, Entity, load_answers, score

ANSWER = Answer.from_yaml("""
spec:
  aliases: [[cart-service, cart-pod]]
  groups:
    - {id: fault, kind: NetworkPolicy, namespace: shop, filter: ['block-all\\b'], root_cause: true}
    - {id: cart-service, kind: Service, namespace: shop, filter: ['cart\\b']}
    - {id: cart-pod, kind: Pod, namespace: shop, filter: ['cart-.*']}
""")
POD = Answer.from_yaml("""
groups:
  - {id: a, kind: Pod, namespace: shop, filter: ['cache-.*'], root_cause: true}
  - {id: b, kind: ConfigMap, namespace: shop, name: flags, root_cause: true}
""")


@pytest.mark.parametrize(
    ("named", "top1", "top3", "precision"),
    [
        (["shop/NetworkPolicy/block-all"], True, True, 1.0),
        (["NetworkPolicy/block-all"], True, True, 1.0),
        (["shop/Service/cart", "shop/NetworkPolicy/block-all"], False, True, 0.5),
        (["other/NetworkPolicy/block-all"], False, False, 0.0),
        (["shop/Deployment/cart"], False, False, 0.0),
        (["nonsense"], False, False, 0.0),
        ([], False, False, 0.0),
    ],
)
def test_one_cause(named, top1, top3, precision):
    got = score(ANSWER, named)
    assert (got.top1, got.top3, got.precision_at_full_recall) == (top1, top3, precision)


def test_every_cause_is_needed_for_any_precision():
    assert score(POD, ["shop/Pod/cache-7f"]).precision_at_full_recall == 0
    both = ["shop/Pod/cache-7f", "shop/ConfigMap/flags"]
    assert score(POD, both).precision_at_full_recall == 1


def test_deployment_and_its_pods_are_one_workload_and_count_once():
    named = ["shop/Deployment/cache", "shop/Pod/cache-7f", "shop/ConfigMap/flags"]
    assert score(POD, named).precision_at_full_recall == 1


def test_similar_names_do_not_match():
    assert POD.match(Entity("Pod", "cacheless", "shop")) is None
    assert ANSWER.match(Entity("Service", "cartography", "shop")) is None


def test_a_fact_is_relevant_if_it_names_something_in_the_answer():
    assert ANSWER.mentions("cart -> db calls=3 errors=2")
    assert ANSWER.mentions("Warning BackOff shop/Pod/cart-7f x3")
    assert not ANSWER.mentions("KubeSchedulerDown severity=critical namespace=-")


def test_only_requested_answers_are_loaded(tmp_path):
    good = "groups: [{id: a, kind: Pod, name: x, root_cause: true}]"
    file = tmp_path / "a.jsonl"
    file.write_text(
        json.dumps({"scenario_id": "Scenario-4", "ground_truth_yaml": good})
        + "\n"
        + json.dumps({"scenario_id": "Scenario-1", "ground_truth_yaml": "{not: [valid"})
    )
    assert list(load_answers(file, DEV)) == [4]
