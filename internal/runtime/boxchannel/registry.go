package boxchannel

import "errors"

var errUnavailable = errors.New("runtime channel unavailable")

type registeredConnection struct {
	session  string
	launchID string
	podUID   string
	bootID   string
	close    func(string)
}

type connectionRegistry struct {
	metrics *channelMetrics
}

func (*connectionRegistry) add(_ *registeredConnection) error                 { return nil }
func (*connectionRegistry) remove(_ *registeredConnection)                    {}
func (*connectionRegistry) lookup(_, _ string) (*registeredConnection, error) { return nil, nil }
