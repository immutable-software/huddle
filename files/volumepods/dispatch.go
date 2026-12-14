package volumepods

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/andrewmyhre/huddle/files/broker"
	"github.com/andrewmyhre/huddle/files/brokerclient"
)

// Dispatcher is the files client the routes use when per-volume pods are on.
// A project key carrying KeyPrefix goes to that volume's pod; every other key
// (and Remove, and the lifecycle calls) goes to the shared broker unchanged.
type Dispatcher struct {
	*brokerclient.Client
	m *Manager
}

// NewDispatcher wraps the shared broker's client.
func NewDispatcher(shared *brokerclient.Client, m *Manager) *Dispatcher {
	return &Dispatcher{Client: shared, m: m}
}

// pick returns the client for project and the key to send it.
func (d *Dispatcher) pick(project string) (c *brokerclient.Client, key string, pod bool, err error) {
	k, ok := strings.CutPrefix(project, KeyPrefix)
	if !ok {
		return d.Client, project, false, nil
	}
	c, err = d.m.ClientFor(k)
	return c, k, true, err
}

// after drops the pod on a transport failure and marks the answer.
func (d *Dispatcher) after(ctx context.Context, c *brokerclient.Client, key string, pod bool, err error) error {
	if pod && errors.Is(err, brokerclient.ErrUnavailable) && ctx.Err() == nil {
		d.m.Drop(context.WithoutCancel(ctx), key, c)
	}
	return err
}

// touching marks the volume used on every read, so a long download is not
// reaped under itself.
type touching struct {
	io.ReadCloser
	m   *Manager
	key string
}

func (t touching) Read(p []byte) (int, error) { t.m.Touch(t.key); return t.ReadCloser.Read(p) }

func (d *Dispatcher) wrap(c *brokerclient.Content, key string, pod bool) *brokerclient.Content {
	if pod && c != nil && c.Body != nil {
		c.Body = touching{c.Body, d.m, key}
	}
	return c
}

func (d *Dispatcher) List(ctx context.Context, project, path string) (*broker.ListResponse, error) {
	c, key, pod, err := d.pick(project)
	if err != nil {
		return nil, err
	}
	r, err := c.List(ctx, key, path)
	return r, d.after(ctx, c, key, pod, err)
}

func (d *Dispatcher) Stat(ctx context.Context, project, path string) (*broker.Entry, error) {
	c, key, pod, err := d.pick(project)
	if err != nil {
		return nil, err
	}
	r, err := c.Stat(ctx, key, path)
	return r, d.after(ctx, c, key, pod, err)
}

func (d *Dispatcher) Content(ctx context.Context, project, path string, opt brokerclient.ReadOptions) (*brokerclient.Content, error) {
	c, key, pod, err := d.pick(project)
	if err != nil {
		return nil, err
	}
	r, err := c.Content(ctx, key, path, opt)
	return d.wrap(r, key, pod), d.after(ctx, c, key, pod, err)
}

func (d *Dispatcher) Download(ctx context.Context, project, path string, opt brokerclient.ReadOptions) (*brokerclient.Content, error) {
	c, key, pod, err := d.pick(project)
	if err != nil {
		return nil, err
	}
	r, err := c.Download(ctx, key, path, opt)
	return d.wrap(r, key, pod), d.after(ctx, c, key, pod, err)
}

func (d *Dispatcher) Zip(ctx context.Context, project string, paths []string) (*brokerclient.Content, error) {
	c, key, pod, err := d.pick(project)
	if err != nil {
		return nil, err
	}
	r, err := c.Zip(ctx, key, paths)
	return d.wrap(r, key, pod), d.after(ctx, c, key, pod, err)
}

func (d *Dispatcher) ZipPreflight(ctx context.Context, project string, paths []string) (*broker.ZipPreflight, error) {
	c, key, pod, err := d.pick(project)
	if err != nil {
		return nil, err
	}
	r, err := c.ZipPreflight(ctx, key, paths)
	return r, d.after(ctx, c, key, pod, err)
}

func (d *Dispatcher) Upload(ctx context.Context, project, path string, body io.Reader, size int64, opt brokerclient.WriteOptions) (*broker.Entry, bool, error) {
	c, key, pod, err := d.pick(project)
	if err != nil {
		return nil, false, err
	}
	e, created, err := c.Upload(ctx, key, path, body, size, opt)
	return e, created, d.after(ctx, c, key, pod, err)
}

func (d *Dispatcher) Mkdir(ctx context.Context, project, path string, parents bool) (*broker.Entry, error) {
	c, key, pod, err := d.pick(project)
	if err != nil {
		return nil, err
	}
	r, err := c.Mkdir(ctx, key, path, parents)
	return r, d.after(ctx, c, key, pod, err)
}

func (d *Dispatcher) Move(ctx context.Context, project, from, to string, overwrite bool) error {
	c, key, pod, err := d.pick(project)
	if err != nil {
		return err
	}
	return d.after(ctx, c, key, pod, c.Move(ctx, key, from, to, overwrite))
}

func (d *Dispatcher) DeleteEntry(ctx context.Context, project, path string, recursive bool) error {
	c, key, pod, err := d.pick(project)
	if err != nil {
		return err
	}
	return d.after(ctx, c, key, pod, c.DeleteEntry(ctx, key, path, recursive))
}
