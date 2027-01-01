package main

// openSearch opens the transcript search bar in place of the completion
// menus, which would otherwise take its keys.
func (a *attachUI) openSearch() {
	a.menu = nil
	a.resetHostedFiles()
	a.screen.OpenSearch()
}
