# Built-in monitoring instead of Prometheus

Marineris samples the server's own counters and Docker's stats API itself (every 10 s) and keeps the series in a SQLite file of its own, separate from its main database: raw samples for 24 h, 1-minute averages for 7 days, 15-minute averages for 90 days. The graphs and the Status dashboard read from there.

Alerts do not: they judge the figures of each round as it ends, and the averages of the memory that Marineris holds in memory. A full disk, when the file can no longer be written, is what an Alert has to announce: it must not stop the watch. After a restart, the averages of the memory therefore start again.

The file is separate so that the main database, which holds everything the server is rebuilt from, stays small and is never touched by a history that is written all the time. Losing the measurements is harmless: a damaged file is replaced by an empty one, and a backup may leave it out.

Prometheus with cAdvisor is the usual answer, but it is built for fleets of machines. On one internet-facing server it adds two containers, another endpoint to secure and another store to back up, for a history Marineris's graphs and fixed Alerts do not need. This follows what single-machine platforms such as Cosmos do.

If a server ever needs Prometheus, Marineris can expose a read-only `/metrics` endpoint without undoing this.
