# Storage Based Remediation (SBR) BlockPerNode and NHC

NHC is the detector and request creator for SBR. It watches Node conditions,
creates a `StorageBasedRemediation` CR from the configured template, and deletes
the CR after the node recovers and `healthyDelay` has elapsed. NHC never fences
or reboots a node itself. The SBR agent and peer controllers handle the local
probe, the offer/accept protocol, the OutOfService taint and cleanup.

No NHC code change is required for SBR BlockPerNode. The work is configuration
and operational policy.

## Reference manifest

Use [the reference NodeHealthCheck](../config/samples/remediation_v1alpha1_nodehealthcheck_sbr_blockpernode.yaml)
and replace the template namespace/name with the `StorageBasedRemediationTemplate`
installed by the SBR operator.

## Watch only `SBRStorageUnhealthy=True`

NHC treats the entries in `spec.unhealthyConditions` as OR rules. Configure
exactly one SBR condition:

```yaml
unhealthyConditions:
  - type: SBRStorageUnhealthy
    status: "True"
    duration: 30s
```

Do **not** add `Ready=False` or `Ready=Unknown`. Those conditions also fire on
API, network or kubelet isolation while storage can stay healthy, and NHC would
then create an SBR request for a storage-healthy node. The local agent reports
`SBRStorageUnhealthy=True` only after its failure count reaches the configured
threshold; a watcher can also report expiry after valid reads show no completed
probe progress.

A failed probe read alone does not establish expiry. If the watcher cannot
determine expiry or recovery, it leaves a valid `True` condition in place.

## Policy fields

| Field | SBR BlockPerNode guidance |
|---|---|
| `unhealthyConditions` | Only `SBRStorageUnhealthy=True`; set `duration` to the deployment's detection tolerance |
| `minHealthy` / `maxUnhealthy` | Size against the storage failure domain, not the whole cluster. A storage outage can affect several nodes at once |
| `pauseRequests` | Stops new NHC requests, but does **not** stop an SBR autonomous reboot or reverse one already chosen |
| `stormCooldownDuration` | Optional; delay leaving storm mode until the healthy count is stable |
| `healthyDelay` | Delay before NHC requests CR deletion after recovery. `0` deletes immediately; negative disables automatic deletion and requires manual cleanup |
| `remediationTemplate` | One SBR template. Do not configure an escalating list to another provider for the same node/failure domain |
| `escalatingRemediations` | Not compatible with BlockPerNode's no-concurrent-provider rule |

NHC reports and acts on its own conditions. `FencingSucceeded=True` is a bounded
policy result from SBR, not a guarantee that workloads have stopped, volumes
have detached, or the node is isolated from every writer. See the SBR design's
sections on requested remediation and cleanup for the remaining risks.

## Two NHC configurations are not a fallback

NHC uses one Lease per node to serialize request creation. Two `NodeHealthCheck`
CRs that select the same node do not provide independent fallback; their
requests share the same per-node lease. Use one NHC configuration for SBR
BlockPerNode targets.

## Escalation and concurrent providers

BlockPerNode is supported only where no other remediation provider can act on
the same node or failure domain at the same time. This includes Self Node
Remediation, Fence Agents Remediation, Machine Deletion Remediation,
MachineHealthCheck and administrator actions. The SBR owner annotation does not
track or control other providers. Do not use NHC's escalating remediation list
to add a second provider for the same targets.

For SUP-01, the "escalation reading Succeeded" interop check is therefore not
applicable to the reference BlockPerNode configuration: SBR uses one
`remediationTemplate`, and the reference manifest must not contain
`escalatingRemediations`. NHC's generic escalation/Succeeded handling is
unchanged and should be verified separately if a non-SBR deployment uses it.
Using escalation with BlockPerNode would violate the no-concurrent-provider
rule.

## Maintenance and deliberate disruption

Before deliberately disrupting storage or API access, enable SBR detect-only
mode and **verify that the local agent uses it**:

- Pausing NHC alone is insufficient. It stops new requests but not autonomous
  SBR reboots.
- Cordoning a node or adding a maintenance taint is insufficient. SBR cordons
  the target itself as part of an offer.
- Detect-only stops new SBR actions; it cannot reverse a reboot that was
  already chosen.
- A node with no API access can still follow its local policy.

## NHC status and deletion

NHC creates one remediation CR per selected unhealthy node through the
configured template. After the node no longer matches `unhealthyConditions` for
`healthyDelay`, NHC requests CR deletion. The SBR peer then releases its
restrictions when the CR is deleted:

- SBR removes only the cordon and taint it added; pre-existing restrictions are
  preserved.
- Cleanup can remain incomplete if workloads or volume attachments are still
  present; NHC deletion and SBR cleanup have independent deadlines.
- A negative `healthyDelay` means success alone does not cause deletion and an
  administrator must clean up.

## Interop verification checklist

1. Install NHC and SBR with the SBR template in the namespace referenced by the
   NodeHealthCheck.
2. Create the reference NodeHealthCheck; verify it has exactly one
   `SBRStorageUnhealthy=True` condition and no `Ready` conditions.
3. Make a target's storage probe fail past the SBR failure threshold.
4. Verify NHC creates a `StorageBasedRemediation` CR for that node.
5. Verify SBR moves the CR through its request phases and applies/releases
   restrictions under its own policy.
6. Recover the probe and verify the condition clears, NHC waits `healthyDelay`,
   and then deletes the CR.
7. Verify `escalatingRemediations` is empty and no other provider selects the
   same targets.

This checklist covers NHC's side of the contract. SBR's offer/accept, boot
evidence, OutOfService and cleanup behavior is specified and tested in the SBR
repository.
