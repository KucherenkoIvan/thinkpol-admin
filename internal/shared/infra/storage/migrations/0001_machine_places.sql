-- where the owner put each machine on the canvas
CREATE TABLE machine_places (
  machine_id text PRIMARY KEY,
  x          real NOT NULL,
  y          real NOT NULL
);
