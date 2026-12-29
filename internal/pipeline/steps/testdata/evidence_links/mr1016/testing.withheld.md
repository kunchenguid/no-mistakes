## Testing

Disposable stack preparation and focused tests passed. Three live browser scenarios verified persistent AJAX changes, concurrent feedback, rejection recovery, and retry; screenshots and response transcripts were captured, then the stack and transient fixtures were removed.

- Live validation: ✅ go - 3 of 3 scenarios driven live against the product

| Scenario | Result | Live | Evidence |
| --- | --- | --- | --- |
| On the disposable local product, exclude and restore HU: feedback appears without navigation, and both states survive full reloads. | ✅ pass | live | roundtrip.json; hu-excluded.png |
| Save HU and CZ concurrently on a synthetic photo: each checkbox locks while saving and retains independent market feedback. | ✅ pass | live | concurrent.json; both-pending.png; hu-done-cz-pending.png |
| Submit an invalid security token locally: HTTP 403 restores the checkbox, preserves its error when another market saves, and permits a successful retry without navigation. | ✅ pass | live | rejected.json; rejected.png |
