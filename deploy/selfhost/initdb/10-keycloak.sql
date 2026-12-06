-- Keycloak keeps its realm, people and clients in a database of its own,
-- beside CoDNA's, in the same Postgres. Run once, when the volume is new.
CREATE DATABASE keycloak;
