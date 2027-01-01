package app

import "os"

// ContinueHandoff opens the session that continues old from the handoff
// document at path, with old's model and thinking, and makes the document its
// first message. With changeDirectory on, the session is stored under o.Cwd
// like a new one and moved to old's working directory; moveErr reports a
// failed move. With it off, the session opens in old's working directory.
func ContinueHandoff(old *Session, path string, o Options) (s *Session, moveErr error, err error) {
	text, err := os.ReadFile(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return nil, nil, err
	}
	o.Model, o.Thinking = old.Model, old.Thinking
	if o.Config == nil && old.Config != nil {
		o.Config = old.Config.Clone()
	}
	move := old.Config.Settings.ChangeDirectory
	if !move {
		o.Cwd = old.Dir()
	}
	s, err = Open(o)
	if err != nil {
		return nil, nil, err
	}
	s.Agent.InjectFiles("handoff", string(text), []string{path})
	if dir := old.Dir(); move && dir != s.Dir() {
		_, moveErr = s.Change(dir, true)
	}
	return s, moveErr, nil
}
