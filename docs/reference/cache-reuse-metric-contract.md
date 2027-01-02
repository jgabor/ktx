# Runtime-reported cache reuse metric contract

The current machine-readable authority is `tools/bench/contracts/cache-reuse.json`
(`cache-reuse-v2`), activated by
`tools/bench/specs/prompt-cache-token-hit-rate.yaml`. It emits summary schema 5.
Everything here describes token fields reported by the runtime. Provider-request
and provider-internal claims are forbidden.

## Metric

```text
prompt_cache_token_hit_rate =
  sum(cache_read) / sum(uncached_input + cache_read + cache_write)
```

It is token-weighted over all accepted model steps of one attempt. The three
input buckets are disjoint only under the pinned runtime contract, so another
runtime or version is ineligible. The contract's `scope` names the pinned
runtime and version.

- Every contributing bucket must be measured, and their sum positive.
- A measured zero counts. Missing or malformed values stay unavailable and are
  never reconstructed.
- Sums and ratios use exact integer and rational arithmetic.
- Configured provider or model identity is context. It never backfills a source
  event that omitted identity.

## Paired comparison

Only measured attempts paired by cycle are compared. Cold and warm-up attempts
are retained but excluded. A pair is complete only when both attempts have an
available rate and stable provenance under the same protocol. Incomplete or
confounded cycles are listed with reasons. Pairs are never selectively removed
to balance execution order.

For each pair, `d = candidate_rate - baseline_rate`. With at least five complete
pairs, the report gives the mean and a two-sided 95% Student-t interval:

```text
mean(d) +/- t(0.975, n-1) * sample_standard_deviation(d) / sqrt(n)
```

| Result       | Condition                                                    |
| ------------ | ------------------------------------------------------------ |
| Descriptive  | Fewer than five complete pairs                               |
| Higher       | Interval above zero, and quality preserved on the same pairs |
| Lower        | Interval below zero                                          |
| Inconclusive | Interval contains zero                                       |

Quality is preserved when the candidate's mean fact score and full-pass rate on
those pairs are each at least the baseline's. No significance or causal wording
is allowed.

`prompt_cache_token_hit_rate_statement_authorization` records each allowed
statement, its gates, and its reasons. A statement is null unless authorized,
and contradictory or missing evidence fails closed.

## Pipeline cost guard

Summaries add `pipeline_cost_guard`, `accepted`, and `acceptance_reasons`. The
guard uses complete measured pairs only:

1. Sum each side's API-equivalent estimates, and divide by its count of
   full-pass answers. Round each estimate, total, and result to six decimals.
2. Accept the candidate only if its cost per correct answer is strictly lower,
   and its mean fact score and full-pass rate are not lower. A tie is rejected.

Runtime-reported cost stays separate from price-derived estimates, and a
reported zero stays zero. An unavailable or nonfinite estimate is never zero.
Reasons are reported in this order:

1. `incomplete_pairs`
2. `identity_provenance_unstable`
3. `protocol_noncompliant`
4. `estimated_api_cost_unavailable`
5. `estimated_api_cost_nonfinite`
6. `zero_correct_answers`
7. `quality_not_preserved`
8. `candidate_estimated_api_cost_per_correct_not_lower`

A comparison with `accepted:false` is still valid evidence. Ranking keeps that
candidate, marks it ineligible, and orders it below the baseline and accepted
candidates.

## Consecutive-step estimate

A secondary view, always labeled `estimated`, non-ranking, and unable to support
or rescue the primary claim. It takes a prior step `p` and the next step `c`:

```text
P = min(logical_input_p, logical_input_c)
shortfall = P - cache_read_c
estimated_reuse_share = cache_read_c / P
```

- The prior step must show cache activity (`cache_read + cache_write > 0`).
- `cache_read_c > P` makes the pair ineligible; it is not clamped.
- A shortfall up to 1,024 tokens is `within_noise_floor`, otherwise
  `above_noise_floor`. The label changes no value or eligibility.
- Order, retry, reset or compaction, interruption, restart, concurrent sessions,
  and session identity must be positively covered by retained runtime events.
  Silence is not coverage.

The ineligibility reasons and their order are defined in
[`internal/cache/reuse/sequence/estimate.go`](../../internal/cache/reuse/sequence/estimate.go).
No cost or TTL cause is estimated.

## Unsupported claims

Provider request, cache hit, miss, fill, eviction, eligibility, visible prefix,
isolation, TTL cause, missed cost, cross-provider pooling, and causal
compression effect.
