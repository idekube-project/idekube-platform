---
title: Canvas quick start
---

The shortest way through the [Canvas plugin](canvas.md): an administrator allows the tool once, then each teacher connects once.

## A Canvas administrator allows the tool

1. In IDEKube, on the **Canvas** page, choose **Register with an LMS** and copy the link. It works once, within an hour.

   ![The registration link](img/canvas-register-link.png)

2. In Canvas, go to **Admin → Developer Keys → + Developer Key → LTI Registration**, paste the link and choose **Continue**.

   ![Pasting the link in Canvas](img/canvas-paste-link.png)

3. Review what IDEKube asks for and choose **Enable & Close**.

   ![Reviewing the registration](img/canvas-review.png)

4. Go to **Admin → Apps → Manage → IDEKube → Modify availability**, choose **Available** and save. Canvas hides a newly registered tool from every course until then.

   ![Making the tool available](img/canvas-availability.png)

For teachers to give activities course files, also add an API developer key, as [Course files](canvas.md#course-files) says.

## A teacher connects to IDEKube

1. In a course's **Modules**, add an item, choose **External Tool → IDEKube**, then **Connect an IDEKube account**.

   ![Connecting from the tool](img/canvas-teacher-connect-button.png)

2. In the window that opens, sign in to IDEKube with your own account and choose **Connect and continue**. Canvas never signs you in to IDEKube: the connection only tells it who you are there. You can remove it under **Profile → Canvas**.

   ![Connecting the accounts](img/canvas-teacher-connect.png)

3. Back in Canvas, optionally bind a shared team of yours to the course so students can share its quota, pick a template and the course files, choose **Add to the course**, then **Add Item**. Students connect their own accounts the first time they open the activity, and choose whether to open their workspace in the course team or in one of their own teams.

   ![Placing an activity](img/canvas-teacher-place.png)
