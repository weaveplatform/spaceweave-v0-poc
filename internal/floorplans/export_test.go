package floorplans

// IngestInbox and AttachInbox run the callbacks the inbox watcher calls,
// without a watcher, so their error paths can be tested directly.
func (d *Module) IngestInbox(path string) error { return d.watcher.Ingest(path) }

func (d *Module) AttachInbox(drawing, path, role string) error {
	return d.watcher.Attach(drawing, path, role)
}
