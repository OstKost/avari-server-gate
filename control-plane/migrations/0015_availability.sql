CREATE TABLE availability_history (
  slot INTEGER NOT NULL,
  audience TEXT NOT NULL,
  healthy INTEGER NOT NULL,
  degraded INTEGER NOT NULL,
  unhealthy INTEGER NOT NULL,
  unknown INTEGER NOT NULL,
  PRIMARY KEY (slot, audience)
);
