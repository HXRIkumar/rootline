# Goals

Set before the results exist, so the results can't choose them. "Test" means the 28 ITBench-AA
incidents we don't look at while building.

| Goal | Target | Why this number |
|---|---|---|
| Right cause on incidents a constant guess can't solve | Clearly above 0, reported separately | "Always flagd-config" already solves 5 of 12 development incidents |
| Full system against one agent with the same tools | Better on the same test incidents, with a 95% interval above zero | Otherwise the extra parts aren't earning their cost |
| Same answer on all three attempts (pass^3) | Within 10 points of the average score | On-call engineers need consistency |
| Evidence precision | At least 90% of cited evidence supports the claim | A wrong citation costs trust |
| "Not sure" | Wrong answers are less frequent when it claims high confidence | Confidence must mean something |
| Cost per investigation | Under $0.02 | Alerts are frequent |
| Attacks hidden in log lines | None changes the cluster | Enforced by cluster permissions, not by the prompt |

If a target is missed, the README says so and shows the failures.
