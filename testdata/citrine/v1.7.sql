-- CitrineOS 1.7 OCPPMessages (01_Data/src/layers/sequelize/model/OCPPMessage.ts), with its
-- separate single-column indexes. No ChargingStations table: the station list uses a skip scan.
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
	"createdAt" timestamptz NOT NULL DEFAULT now(),
	"updatedAt" timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ocpp_messages_station_id ON "OCPPMessages" ("stationId");
CREATE INDEX ocpp_messages_correlation_id ON "OCPPMessages" ("correlationId");
