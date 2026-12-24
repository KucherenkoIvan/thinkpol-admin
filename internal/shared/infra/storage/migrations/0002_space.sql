-- the draft, the published maps, undo and the places, as one JSON document
CREATE TABLE space (
  id   integer PRIMARY KEY CHECK (id = 1),
  body blob NOT NULL
);

DROP TABLE machine_places;
