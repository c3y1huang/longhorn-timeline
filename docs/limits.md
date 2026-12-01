# Limits of longhorn-timeline

The timeline shows what the logs in a support bundle say about one volume.
An empty stretch in the timeline does not always mean that nothing happened.
This file lists the cases where the tool shows less than what happened, and
the cases where a log line says more than what happened.

## How to read the evidence

Each entry says what it rests on, in one of three forms:

- "Verified in <file>": the source shows that no such line exists.
- "No bundle seen so far has a line for this": the entry rests on bundles
  alone.
- "The tool does not read this": the logs have it, and the tool leaves it
  out. The entry says what change would lift the limit.

The bundles are four support bundles: two of Longhorn v1.14.0-dev, one of
v1.13.1-rc3, and one of v1.13.1. The tool was run on five volumes, all of
the v2 data engine.

Some entries say "file and function not recorded yet". The source was
checked for them, but this file does not have the place in the source yet.

## 1. In the logs, but not in the timeline

The tool does not read these. The last column says what would lift the
limit.

| Limit | Effect on the timeline | What would lift it |
|---|---|---|
| A volume that is not in the YAML of the bundle, for example because it was deleted before the bundle was collected. | The tool builds the timeline from the logs alone, and says so. It does not know the data engine, the node of an object, or how many objects the volume had. It finds an engine, an engine frontend, and a replica by the form of the name only. | Nothing in the tool: the bundle does not have the YAML. |
| A volume name that the YAML does not have is an error only if no log line mentions it. A mention is a whole word. | A wrong name that is also an ordinary word in the logs, such as `volume`, gives a timeline with no events and a high LEFT OUT count, and not an error. | A stricter test for a mention. |
| The logs of a node end at different times. The pod logs end when the bundle is collected, and the files on a node end a little later. | After the log of a source ends on a node, the timeline has no rows from it, whatever happened. The LOGS END column has the time of the last line. It does not say why the log ends there: a program that wrote nothing also has an early last line. | Nothing in the tool: the bundle does not have the lines. |
| Volumes with erasure coding. The spdk_tgt lines name parts such as `shard-vol-1-0` and `vol-1-ec`. | These lines are not linked to the volume. In one bundle that is about 1300 lines of one volume. | A rule for these names in `resolve.ObjectInName`. |
| spdk_tgt lines in a pod log. The tool reads only `spdk_tgt.log` of each node. | A node without that file has no spdk events. | Read the pod log of the instance-manager, and cut off the time that the container runtime writes in front of each line. |
| Old spdk_tgt files, `spdk_tgt.log.1` and `.2`. | The tool reads them, but no bundle has one, so this was never run on real data. | A bundle that has one. |
| Volumes of the v1 data engine. Their instance-manager has no node file, so its pod log is the only source. | The pod log is gone when the pod is deleted. The tool was never run on a v1 volume. | A bundle with a v1 volume. |
| Compressed system log files. | The tool skips them. The node is listed under "No log" if it has no other file. | Read compressed files. |
| Kernel lines of the form "message repeated N times". | The message inside is not read. The JSON output counts these lines. | Read the message, and add N events. |
| Lines that give a reason and name no object, such as "Failed to restore delta block backup". | The event of the failure has no reason. See list 2 for a failure with no reason line at all. | Link the line to the event before or after it in the same file. |
| The URL of a backup names the volume that the backup was made from. | The LEFT OUT count of that volume includes restore lines of other volumes. | Do not look for a volume name inside a backup URL. |
| The steps of a restore on the restore frontend, such as "Starting backup restore for backup". | They are counted as LEFT OUT. The timeline shows when the restore frontend is made and taken away. | Patterns for these lines. |
| Why a connection of spdk_tgt failed, such as "Connection refused". | The timeline shows "reconnect failed" without the reason. The reason changes from one try to the next, and a row for each would stop the rows from collapsing. | A field that a collapsed row can list. |
| Which host timed out in a "host disconnected" row. | A target can have two hosts that time out in turns. The collapsed row does not say which. The raw line of the first event has it. | The same as above. |
| The checks before an expansion, and the expansion of the parts of a volume with erasure coding. | They are counted as LEFT OUT. | Patterns for these lines, if they turn out to matter. |
| Lines of other programs in a system log, such as the kubelet. | The summary counts the ones that mention the volume, under OTHER PROGRAMS. | Read more programs. |

## 2. Not in any log

| What is missing | Evidence | What the tool does |
|---|---|---|
| Which subsystem an NVMe controller joined, and so which block device it serves. | Verified in `core.c` of the kernel. Function not recorded yet. | It infers the subsystem from the rule that controllers with the same NQN join one subsystem. It marks the field "(inferred)". It checks the result against the instance-manager log when that log names the controller. |
| Which volume a device-mapper device such as `dm-0` belongs to. | No bundle seen so far has a kernel line for this. Only the line of the instance-manager that creates the device has the link. | It takes the link from that line. Without the instance-manager log of the node for that time, kernel lines about the device are counted as NOT LINKED. |
| A device-mapper device that went away in a boot. | Verified in the source of the instance-manager: it writes no line for it. File and function not recorded yet. | It ends the device at the first line that the kernel writes after the boot. This needs the system log of the node. |
| A replica mode that changes to WO. | Verified in `engine.go` of longhorn-spdk-engine: no log line sets WO. | It shows "rebuild: started", which stands for the change. |
| Kernel lines that the kernel dropped. The kernel limits how many lines of one kind it writes. | Verified in the kernel source, including the limits of each ext4 filesystem and the shared limit for mount lines. File and function not recorded yet. | It shows the "Kernel dropped" lines. Every count of failed I/O and of ext4 lines is a lower bound. |
| Why a restore failed, when it fails right after "Restoring backup". | No bundle seen so far has a line for this. It rests on one failure in one of the four bundles. | It shows "restore: failed" with no error. |
| A volume that becomes faulted in some other way than through a dead engine or a dead engine frontend. | No bundle seen so far has a line for this. One volume in one of the four bundles is faulted in the YAML, and the last line about its robustness says "became degraded". | It shows the changes that the manager wrote. The last robustness event of a log is not always the robustness at the end. The event of the source "yaml" is the robustness when the bundle was collected. |

## 3. Lines whose wording says more than what happened

| Line | Written in | What happened | Wording that would be true | How the timeline shows it |
|---|---|---|---|---|
| `Recovered engine frontend <name> for volume <name> from persisted record` | `recoverEngineFrontends` in `server.go` | The instance-manager has read the saved record. The recovery has not run yet. | `Loaded the persisted record of engine frontend <name>, starting recovery` | `recovery: started` |
| `Backup restore complete, tearing down NVMe-TCP frontend` | longhorn-spdk-engine. File and function not recorded yet: the log line does not give them. | The restore ended. It is written after a restore that failed too. | `Backup restore ended, tearing down NVMe-TCP frontend` | `lifecycle: deleting` of the restore frontend |
| `Removing linear dm device` | `removeLinearDmDevice` in `initiator.go` | The instance-manager tries to remove the device. No line says that it worked. | Keep the line, and add `Removed linear dm device` after the removal worked. | `state: removing` |
| `Engine <name>-ef-0 failed to expand from size ... to ...` | longhorn-spdk-engine. File and function not recorded yet: the log line does not give them. | The engine frontend writes it about itself. | `Engine frontend <name> failed to expand from size ... to ...` | `expansion: failed` of the engine frontend |

The first three are verified in the source. The fourth is from one bundle,
and is not checked in the source.
