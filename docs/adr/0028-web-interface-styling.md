# Build the web interface on shadcn/ui

The web interface replaces the planned desktop app. Use shadcn/ui with its Base UI components and Tailwind CSS, and solid LunIcons instead of Lucide. shadcn copies component source into `apps/web/src/components/ui`, so we can change it freely. Keep the conversation, question card, composer and assistant characters as our own React components.

Use [Streamdown](https://streamdown.ai) for assistant messages, because it renders incomplete Markdown while text is still arriving. Use [Diffs](https://diffs.com) for code changes, and load it only when a conversation contains one.

Use [TanStack Virtual](https://tanstack.com/virtual) for conversations from the start, because following a reply, loading earlier messages, and keeping the reading position all depend on how the list is built. Messages need stable ids, and anything opened inside a message is remembered by the conversation, since rows are removed when they scroll out of view. The cost is that browser search and text selection only reach the messages currently drawn.

Draw the assistants with [bot-mascot](https://github.com/orbiq-one/bot-mascot) in its felt material: Crumble is a bear, Johannes a penguin. Their shapes are JSON files in `apps/web/src/mascots`. Large ones are animated and show the assistant's state, small ones in lists stay still. The engine adds about 295 KB compressed, so it loads separately and the page works before it arrives.

Light is the main theme and dark is the second one. Color belongs to the assistants: their character, your messages to them, their send button and their status. Everything else stays neutral, with as few frames as possible.

An earlier version of this decision chose Base UI with Panda CSS and rejected shadcn/ui. Drawing every control by hand did not reach the quality we wanted. Panda was never installed, so the change cost little. The tradeoff is that shadcn's defaults are widely used: color and personality have to come from our own components.
