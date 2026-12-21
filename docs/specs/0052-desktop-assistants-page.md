# 0052 — Desktop Assistants page

**Status:** Accepted · **Milestone:** M8 · Follow-up to #19

The sidebar opens a dedicated Assistants page, with a list of assistants and sections for model defaults, memory, and responsibilities. Listing, creating, and adding assistant memory work without a project selected. Assigning and triggering responsibilities still require a checkout; opening the page never starts work.

The desktop stores project-chat model defaults by stable assistant ID, with no credentials. These are local preferences, not runtime profile settings: they affect future sends and assignments in this app's project-agent chats. Only the Assistants page can change or reset this preference. Assistant chat composers have no model picker. A refused draft remains editable and links to the assistant settings. Regular conversations retain their composer picker.

The page extends the existing assistant client and commands rather than duplicating membership, memory, or responsibility rules in Swift. Test persistence, checkout scoping, updates in open chats, and that editing preferences does not start a run.
