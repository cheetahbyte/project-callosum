package wire

// # Project conversations and questions
//
// A durable host also serves what its runtime has beyond its own workspace,
// on the socket and to paired clients:
//
//	GET  /v1/threads               -> runtime.ProjectThreadsView: recent conversations of all projects
//	GET  /v1/threads/{id}          -> runtime.ConversationView
//	GET  /v1/threads/{id}/runs/{run}/files/{index} -> the bytes of that file in TurnItem.Outputs
//	GET  /v1/questions             -> runtime.UserQuestionsView: questions waiting for the user
//	POST /v1/questions/{id}/answer runtime.UserAnswer -> {}
//
// On the socket only, a durable host also pages through the conversations of
// exactly one checkout, most recently active first:
//
//	GET  /v1/history?workspace=PATH[&before=POSITION][&limit=N] -> runtime.ThreadsPageView
//
// Limit is as for operations.go. A conversation that is used while a client
// pages moves before the first page.
//
// Conversations of other checkouts are read here, not continued: their own
// host runs them. An answer reaches the asking run in whichever process it
// lives. Of competing answers one is used; the others are refused with
// CodeQuestionUnavailable.

// CodeQuestionUnavailable is 409: the question was answered, or the run that
// asked it ended.
const CodeQuestionUnavailable ErrorCode = "question_unavailable"

// CodeUnknownReplyFile is 404: that run of the conversation attached no file
// there, or the host no longer has it as it was saved.
const CodeUnknownReplyFile ErrorCode = "unknown_reply_file"
