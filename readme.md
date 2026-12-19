WeBWorKCal
==================

A simple script to grab the future assignments and due dates to put them on to Google calendar for [WeBWorK](http://webwork.maa.org/).
Sometimes the administrator would like to know when the assignments will due and how many students in the class. So that the administrator can prepare the server for the high load.
There might be some other use cases. Please let me know if you find it useful.

This script will create an event on the Google calendar and using student count, course name, assignment name as event summary and the due date as the event time. Each event is a 30-minute marker that ends at the due time, so an assignment shows on its due day only; the description gives the open and due dates (America/Vancouver). The colour follows the class size: green under 100 students, yellow 100-199, orange 200-399, red 400 or more. Assignments due within 180 days are listed. The summary looks like:

    STUDENT_COUNT-COURSE_NAME-ASSIGNMENT_NAME
Events created by this tool carry a private marker (an extended property holding the course and assignment ids), and only marked events are ever changed or deleted. Other events on the same calendar are left alone, so an existing calendar can be reused. For upgrades, unmarked events titled `COUNT-COURSE-ASSIGNMENT` (the old format) are adopted and marked on the first run; stale ones among them are deleted, as before.

If the event is already on the calendar, the script will try to update it if the due date or student count is different.

Requirements
------------
* WeBWorK database access
* [Google Calendar API](https://console.cloud.google.com/) service account
* A Google Calendar to put the events

Installation
-------------
1. Create a service account, enable the Calendar API, and download the JSON key file.
1. Create a new calendar or use an existing one, and share it with the service account email with "Make changes to events" permission.
1. Load the MySQL procedure

        mysql -u USERNAME -p DATABASE_NAME < assignmentDueProcedure.sql

    The script drops and recreates the procedure, and MySQL deletes a procedure's
    privileges when it is dropped. If the sync uses a least-privilege account,
    grant it access again after every reload, then check it works as that account:

        GRANT EXECUTE ON PROCEDURE webwork.assignment_due TO 'SYNC_USER'@'%';
        -- then, connected as SYNC_USER:
        CALL assignment_due();
1. Build and run (Go 1.27+)

        go build -o webworkcal .
        GOOGLE_APPLICATION_CREDENTIALS=service-account.json CALENDAR=xxx DB_HOST=xxx DB_USER=webwork DB_PASSWORD=xxx DB_NAME=webwork ./webworkcal
1. Optionally, create a cron job for automatic update.

Configuration
-------------
All configuration is through environment variables. The program sets the MySQL session `time_zone` to UTC itself, so the database server's time zone does not matter.

| Variable | Required | Default |
|---|---|---|
| `CALENDAR` | yes | |
| `DB_HOST`, `DB_USER`, `DB_NAME` | yes | |
| `DB_PASSWORD` | no | empty |
| `DB_PORT` | no | `3306` |
| `GOOGLE_APPLICATION_CREDENTIALS` | yes | `/app/service-account.json` in the image |

Docker
---------------
The image is a static Go binary on `gcr.io/distroless/static` (about 28 MB, runs as non-root).
```
docker build -t webworkcal .
docker run --rm -v $PWD/service-account.json:/app/service-account.json:ro -e CALENDAR=xxx -e DB_HOST=xxx -e DB_PORT=3306 -e DB_USER=webwork -e DB_PASSWORD=xxx -e DB_NAME=webwork webworkcal
```

Developer Notes
--------------------
* The MySQL procedure uses dynamic table names and collecting data from those tables.
* The script uses Google Calendar API with service account.
* I didn't find a lot of documentations on those two topics, so this can be used as a reference.
