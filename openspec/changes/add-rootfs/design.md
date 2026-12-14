# Design

## Context

The native builder creates a run directory and stages each package separately at `stage/<role>/<package>`. It removes the run if a build fails, and does not merge stages. See [proposal.md](proposal.md) for motivation and [specs/rootfs/spec.md](specs/rootfs/spec.md) for behavior.

## Goals / Non-Goals

**Goals:**
- Read only target stages from one existing build run.
- Keep package-stage validation, collision detection, and copying inside one assembly operation.
- Make failure cleanup independent of the source run and existing output paths.

**Non-Goals:**
- Add run manifests or change the builder's staging layout.
- Preserve ownership, timestamps, ACLs, extended attributes, or special permission bits.

## Decisions

- Add `assemble` as a CLI command that resolves each requested package to `stage/target/<package>` under `--run`. Do not traverse or inspect `stage/host`; a missing target stage is an error. Reuse the current run layout instead of changing build output or introducing a manifest.
- Process the requested stages in argument order and walk their entries without following links. Accept only directories and regular files. Track each relative path and its package owner while copying so duplicate files, file/directory conflicts, and directory mode disagreements can report the path and both packages. Copying directly into temporary output avoids a separate validation pass and makes any conflict a cleanup-only failure.
- Copy only ordinary permission bits. Create directories writable in the temporary tree, then apply their staged modes after their contents are copied. Newly created files and directories belong to the assembling user; do not copy source ownership or metadata outside the spec.
- Create the temporary root beside the requested destination so publication stays on the same filesystem. Build the tree there, then publish it with an atomic no-replace rename. If copying or publication fails, remove only the temporary tree and leave the run untouched. Reject an output path inside the build run so temporary or final output cannot become assembly input.
- Require the destination not to exist. Create missing parent directories as needed; the destination itself appears only after the complete tree is ready.

## Risks / Trade-offs

- A package stage may change while it is being copied → Treat build runs as user-controlled local input; reject links and special files as encountered, and report read or copy errors rather than publishing incomplete output.
- A no-replace rename is platform-specific → Keep publication behind a small platform-appropriate operation and fail explicitly if the host cannot provide the required atomic no-replace behavior; do not fall back to an overwrite-capable rename.
- Creating missing parent directories may leave empty parents after a failed assembly → Clean up the temporary tree, but do not remove parent directories that may have existed or contain unrelated data.
