# Copyright ThePhaseless 2026
# SPDX-License-Identifier: MPL-2.0

# Adds one series and one movie to a throwaway Bazarr, which otherwise learns
# about them only from Sonarr and Radarr. Run it inside the container.
import sqlite3
db = sqlite3.connect("/config/db/bazarr.db")
db.execute("insert or ignore into table_shows (sonarrSeriesId, path, title, tvdbId, audio_language, alternativeTitles, tags, monitored, seriesType, year) values (11, '/tv/a', 'A', 1, '[]', '[]', '[]', 'True', 'standard', '2000')")
db.execute("insert or ignore into table_movies (radarrId, path, title, tmdbId, audio_language, alternativeTitles, tags, monitored, year) values (21, '/m/a', 'M', '5', '[]', '[]', '[]', 'True', '2000')")
db.commit()
