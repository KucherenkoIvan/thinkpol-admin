package domain

import "github.com/KucherenkoIvan/go-kernel/ddd"

const SpaceChangedEventName = "SpaceChangedEvent"

type SpaceChangedEvent = ddd.Event[struct{}]

func NewSpaceChangedEvent() SpaceChangedEvent {
	return ddd.NewEvent(SpaceChangedEventName, struct{}{})
}

const MapPublishedEventName = "MapPublishedEvent"

type MapPublished struct {
	// First: no node is there to bring it to the others.
	First bool
}

// BackupOutdatedEvent says that the last map isn't in the folder for backups.
type BackupOutdatedEvent = ddd.Event[struct{}]

const BackupOutdatedEventName = "BackupOutdatedEvent"

func NewBackupOutdatedEvent() BackupOutdatedEvent {
	return ddd.NewEvent(BackupOutdatedEventName, struct{}{})
}

type MapPublishedEvent = ddd.Event[MapPublished]

func NewMapPublishedEvent(p MapPublished) MapPublishedEvent {
	return ddd.NewEvent(MapPublishedEventName, p)
}
