package wire

// # Project conversations and questions
//
// A durable host also serves what its runtime has beyond its own workspace,
// on the socket and to paired clients:
//
//	GET  /v1/threads               -> runtime.ProjectThreadsView: recent conversations of all projects
//	GET  /v1/threads/{id}          -> runtime.ConversationView
//	GET  /v1/questions             -> runtime.UserQuestionsView: questions waiting for the user
//	POST /v1/questions/{id}/answer runtime.UserAnswer -> {}
//
// Conversations of other checkouts are read here, not continued: their own
// host runs them. An answer reaches the asking run in whichever process it
// lives. Of competing answers one is used; the others are refused with
// CodeQuestionUnavailable.

// CodeQuestionUnavailable is 409: the question was answered, or the run that
// asked it ended.
const CodeQuestionUnavailable ErrorCode = "question_unavailable"
