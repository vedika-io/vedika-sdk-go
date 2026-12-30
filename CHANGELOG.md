# Changelog

## Unreleased

## 0.2.0 - 2026-12-30

- `AnswerFile` is now a finished file the model wrote with code: `ID`, `Title`, `MimeType` and `SizeBytes`. `Columns`, `Rows` and `Text` are gone, and `Show` needs no `"file"`. A stream's `file` events are collected in `Stream.Answer().Files`, and `DownloadFile` takes the `ID`.
- Printing a copy of a `Client` hides the API key too, as printing the client did.
- The help text of `BirthDetails.Timezone` says what the API takes: an offset or a zone name.
- `Question.Container` (skills) is sent as you write it, and `DownloadFile` returns the bytes of a file an answer made.
- `RunTools` asks a question and runs your own tools for it: give each `Tool` a `Run` function, and the results go back until an answer asks for no tool. `Question.MaxIterations` limits the requests. Each round is a request of its own: one that stops on your tools costs its tokens and no platform fee, and the one that brings the answer carries the fee.
- The guide and the help text name the two models, Vedika Pro Ultra and Vedika Pro Ultra Max, chosen with `Model`. `Speed` belongs to retired levels: older code keeps working, and Vedika Pro Ultra answers it, at its price.

## 0.1.1

- `Batch` gives back the answers of the batch. It came back empty, although every question was answered and paid for.

## 0.1.0

The first version: `Ask`, `Stream`, `Batch`, `Conversations`, `Conversation`, `ExtendConversation`,
`ExtendConversationFor`, `CompactConversation`, `DeleteConversation`, `Memory`, `ReplaceMemory`, `DeleteMemory`, `Models`, `CountTokens`, `Wallet`, and `Do` for
every other operation.
