-- CitrineOS 2.0: adds type, payload, raw and ocppConnectionName; partitioned by week.
CREATE TABLE "OCPPMessages" (
	id serial,
	"stationId" varchar(255),
	"correlationId" varchar(255),
	origin varchar(255),
	protocol varchar(255),
	action varchar(255),
	message jsonb,
	"timestamp" timestamptz NOT NULL,
	"tenantId" integer,
	state varchar(255),
	"requestMessageId" integer,
	"stationPkId" integer,
	type varchar(255),
	payload jsonb,
	raw text,
	"ocppConnectionName" varchar(255),
	"createdAt" timestamptz NOT NULL DEFAULT now(),
	"updatedAt" timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY (id, "timestamp")
) PARTITION BY RANGE ("timestamp");
CREATE TABLE "OCPPMessages_default" PARTITION OF "OCPPMessages" DEFAULT;
CREATE INDEX ocpp_lens_station_time ON "OCPPMessages" ("stationId", "timestamp");
