-- CitrineOS 1.9: adds state, requestMessageId and stationPkId, and a ChargingStations table.
CREATE TABLE "ChargingStations" (id varchar(36) PRIMARY KEY);
CREATE TABLE "OCPPMessages" (
	id serial PRIMARY KEY,
	"stationId" varchar(255),
	"correlationId" varchar(255),
	origin varchar(255),
	protocol varchar(255),
	action varchar(255),
	message jsonb,
	"timestamp" timestamptz,
	"tenantId" integer,
	state varchar(255),
	"requestMessageId" integer,
	"stationPkId" integer,
	"createdAt" timestamptz NOT NULL DEFAULT now(),
	"updatedAt" timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX idx_ocppmessages_station_correlation ON "OCPPMessages" ("stationId", "correlationId");
