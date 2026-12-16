# Invoice processing

## Purpose and scope

The invoice service accepts a vendor invoice, queues it for validation, and
records the outcome for later reconciliation. This review follows one
submission through the public API and the background worker.

## Components

| Component | Responsibility | Evidence |
| --- | --- | --- |
| Invoice API | Validates the request and queues the invoice ID. | [api:publish.go:18-26](https://example.invalid/invoice-api/blob/1111111111111111111111111111111111111111/publish.go#L18-L26) |
| Invoice queue | Delivers queued invoice IDs to the worker. | [worker:consume.go:30-39](https://example.invalid/invoice-worker/blob/2222222222222222222222222222222222222222/consume.go#L30-L39) |
| Invoice worker | Checks the invoice and records its processing result. | [worker:consume.go:40-55](https://example.invalid/invoice-worker/blob/2222222222222222222222222222222222222222/consume.go#L40-L55) |

## Request walkthrough

1. The API validates the incoming submission and returns its invoice ID.
2. The invoice queue delivers that identifier to the worker.
3. The worker validates the invoice and records the outcome.

### Data flow

```mermaid
flowchart LR
    api[Invoice API] --> queue[Invoice queue]
    queue --> worker[Invoice worker]
```

## Infrastructure

The synthetic operations team reviewed the staging environment at the
revisions in the appendix. The staging API and worker share a managed queue.
The worker writes processing outcomes to the archive.

![Invoice staging infrastructure](diagrams/infrastructure.png)

## Open questions

- What retention and deletion policy applies to archived processing outcomes?
  The operations team tracks the question in [Retention](context.md#retention).

## Revision appendix

| Repository | Reviewed revision |
| -------------------- | ------------------------------------------------ |
| Invoice API | [1111111111111111111111111111111111111111](https://example.invalid/invoice-api/tree/1111111111111111111111111111111111111111) |
| Invoice worker | [2222222222222222222222222222222222222222](https://example.invalid/invoice-worker/tree/2222222222222222222222222222222222222222) |
