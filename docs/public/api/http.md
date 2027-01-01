# Control plane routes

The control plane exposes runtime operations over HTTP.
See the [runtime packages](runtime.md) for Go declarations.
The [published contracts](https://github.com/OpenRAE/rae/tree/main/contracts)
give the exchanged data formats.

## Snapshot response

The [read roles](../guides/control-plane.md) give access to `GET /snapshot` for the target.
The response header `X-Raes-Snapshot-Revision` identifies the stored revision.

Use `participant_episode_results` for the current episode state.
Use `participant_episode_history` for the terminal event and its `terminal_reason`.
The participant address, episode ID and sequence number identify the episode in that history.

The store can contain private trial data in these fields of the
[runtime snapshot](https://github.com/OpenRAE/rae/blob/0c71352a7cb1ba11be2353f51f4612632ea597d2/contracts/schemas/snapshots/runtime-snapshot-v1.json).
The HTTP response always gives an empty object (`{}`) for each field.

- `participant_episode_closure_records`
- `mixed_composition_states`
- `mixed_composition_history`

The response does not show if the store contains these records.
