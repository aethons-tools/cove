---
summary: How to stand up a Jam's signal hub on Google Cloud — the Pub/Sub topic and the Jam's subscription, the `jam-hub` receiver on Cloud Run with its secrets, the two service accounts, the GitHub, Linear and GitLab webhooks pointed at it, the Jam's serve config and egress, and how to check it end to end.
read_when: You are setting up, moving, or tearing down a Jam's signal hub on Google Cloud, adding a GitHub, Linear or GitLab source to it, or rotating a webhook secret or the Jam's key.
owns: the Google Cloud setup runbook for the signal hub (topic, subscription, receiver, service accounts, secrets, webhooks, the check). Does NOT own the hub model or `runtime.signal-hub` (jam/signal-hub.adoc), or the receiver's routes and variables (receiver.md).
prereqs: ../jam/signal-hub.md for what the hub is; receiver.md for the receiver's config
tier: leaf
updated: 2026-12-09
---

# Setting up the signal hub on Google Cloud

One Google Cloud project holds one Jam's hub:
a topic, one subscription per Jam, the receiver, and two service accounts.
The examples use the project `acme-jam`,
the GitHub connection `gh-acme`,
and the Linear connection `linear-acme`.

## Create the topic and the subscription

1. Enable Pub/Sub, Cloud Run, and Secret Manager:

   ```
   gcloud services enable pubsub.googleapis.com run.googleapis.com secretmanager.googleapis.com --project acme-jam
   ```
2. Create the topic and this Jam's subscription,
   keeping a day of signals for a Jam that is down:

   ```
   gcloud pubsub topics create jam-signals --project acme-jam
   gcloud pubsub subscriptions create jam-main --topic jam-signals \
     --message-retention-duration 1d --ack-deadline 30 --project acme-jam
   ```

## Deploy the receiver

1. Store each source's webhook secret in Secret Manager.
   Use the same value as the connection's `webhook-cred` in Jam,
   so the source can also point at Jam directly:

   ```
   printf %s "$GH_SECRET" | gcloud secrets create jam-hub-gh-acme --data-file=- --project acme-jam
   printf %s "$LINEAR_SECRET" | gcloud secrets create jam-hub-linear-acme --data-file=- --project acme-jam
   ```
2. Create the receiver's service account,
   and let it publish to the topic and read only its secrets:

   ```
   gcloud iam service-accounts create jam-hub-receiver --project acme-jam
   gcloud pubsub topics add-iam-policy-binding jam-signals --project acme-jam \
     --member serviceAccount:jam-hub-receiver@acme-jam.iam.gserviceaccount.com --role roles/pubsub.publisher
   gcloud secrets add-iam-policy-binding jam-hub-gh-acme --project acme-jam \
     --member serviceAccount:jam-hub-receiver@acme-jam.iam.gserviceaccount.com --role roles/secretmanager.secretAccessor
   ```

   Repeat the last command for each secret.
3. Copy the release image of `jam-hub` (`ghcr.io/aethons-tools/jam-hub`, private, like Jam's own)
   into an Artifact Registry repository,
   because Cloud Run can't pull from ghcr.io:

   ```
   gcloud artifacts repositories create jam --repository-format docker --location us-central1 --project acme-jam
   docker pull ghcr.io/aethons-tools/jam-hub:<version>
   docker tag ghcr.io/aethons-tools/jam-hub:<version> us-central1-docker.pkg.dev/acme-jam/jam/jam-hub:<version>
   docker push us-central1-docker.pkg.dev/acme-jam/jam/jam-hub:<version>
   ```
4. Deploy it,
   open to unauthenticated callers
   (the webhook signature is its only check):

   ```
   gcloud run deploy jam-hub --project acme-jam --region us-central1 \
     --image us-central1-docker.pkg.dev/acme-jam/jam/jam-hub:<version> \
     --service-account jam-hub-receiver@acme-jam.iam.gserviceaccount.com \
     --allow-unauthenticated --min-instances 0 --max-instances 3 \
     --set-env-vars 'JAM_HUB_TOPIC=gcppubsub://projects/acme-jam/topics/jam-signals,JAM_HUB_SOURCES=gh-acme=github linear-acme=linear' \
     --set-secrets JAM_HUB_SECRET_GH_ACME=jam-hub-gh-acme:latest,JAM_HUB_SECRET_LINEAR_ACME=jam-hub-linear-acme:latest
   ```

   The command prints the service URL, such as `https://jam-hub-…run.app`.

## Point the webhooks at the receiver

* **GitHub:** on the organization, or on each repository the Jam's agents work in,
  add a webhook to `https://<receiver>/hooks/gh-acme`,
  media type `application/json`, with the source's secret,
  for the events **Pull requests**, **Pull request reviews**, **Pull request review comments**,
  **Issues**, **Issue comments**, **Pushes**, **Check suites**, **Check runs**, and **Statuses**.
* **Linear:** in the workspace's API settings,
  add a webhook to `https://<receiver>/hooks/linear-acme`
  for **Issues**, **Comments**, and **Issue labels**,
  and set its signing secret to the source's secret.
* **GitLab:** in the project's **Settings > Webhooks**,
  add a webhook to `https://<receiver>/hooks/<source>` (a `gitlab` source in `JAM_HUB_SOURCES`)
  for **Issues events**, **Comments**, **Merge request events**, and **Pipeline events**,
  and set its **Secret token** to the source's secret.
  Add a webhook with these events, to the source of the connection that reads them, on each project whose merge requests the PR watcher reads,
  so a review or a CI result reaches Jam at once ([PR watcher](../jam/pr-watcher.md#when-it-reads)).

## Connect the Jam

1. Create the Jam's service account,
   let it publish to the topic and read its own subscription,
   and make it a key:

   ```
   gcloud iam service-accounts create jam-main --project acme-jam
   gcloud pubsub topics add-iam-policy-binding jam-signals --project acme-jam \
     --member serviceAccount:jam-main@acme-jam.iam.gserviceaccount.com --role roles/pubsub.publisher
   gcloud pubsub subscriptions add-iam-policy-binding jam-main --project acme-jam \
     --member serviceAccount:jam-main@acme-jam.iam.gserviceaccount.com --role roles/pubsub.subscriber
   gcloud iam service-accounts keys create jam-main.json \
     --iam-account jam-main@acme-jam.iam.gserviceaccount.com
   ```
2. On a machine outside Google Cloud, add the key to the Jam's credentials file as `jam-hub-reader`
   (on a Google Cloud VM, attach the service account instead and skip the key)
   ([credentials](../jam/credentials.md)),
   demand it in the serve config,
   and set `runtime.signal-hub`
   ([config](../jam/signal-hub.md#config-runtimesignal-hub)).
3. Allow the Jam host's egress to `pubsub.googleapis.com` and, with a key, `oauth2.googleapis.com` (where the key is exchanged for a token), both on 443.
4. Restart serve.

## Check it

1. In GitHub, on the webhook's **Recent Deliveries**, redeliver the `ping`:
   the receiver answers `200`.
2. Optionally, before you connect the Jam,
   open or comment on a pull request in a watched repository,
   then pull the signal it published
   (once the Jam reads the subscription, it takes them first):

   ```
   gcloud pubsub subscriptions pull jam-main --auto-ack --limit 5 --project acme-jam
   ```
3. Once the Jam is connected,
   comment on an issue on a Requisitioner's tracker
   (a Linear issue, or an issue in a GitHub Issues tracker's repository).
   A pull request or CI event counts for the connection that reads that repository's or project's pull requests,
   whose PR watcher follows its webhook health ([PR watcher](../jam/pr-watcher.md#when-it-reads)).
   Within a few seconds,
   Jam's status (`GET /admin/signal-hub`) shows the bus as `healthy`,
   and the status of each Requisitioner on that tracker's connection
   reports its webhooks as `healthy`
   ([webhooks](../jam/requisitioner.md#webhooks-and-the-backstop-poll)).
4. If the webhooks stay `not heard from`,
   check the webhook's answer in **Recent Deliveries**
   and the receiver's logs (`gcloud run services logs read jam-hub`),
   which name each delivery's source, signal id, and answer.
   If the bus fails for over a minute,
   the `signal-hub:bus` condition names the last error.

## Rotate a secret or the key

* **A webhook secret:** add a version in Secret Manager,
  redeploy `jam-hub` (it reads `latest` on start),
  then change the secret in GitHub, Linear or GitLab and in the Jam's credentials file.
  Deliveries signed with the old secret are refused (`401`) in between;
  redeliver them from the source.
* **The Jam's key:** create a new key, replace it in the credentials file,
  restart serve, then delete the old key.

## Cost

The receiver scales to zero,
and a signal is well under 1 KiB,
so a Jam's hub normally stays within Cloud Run's and Pub/Sub's free tiers.
Check the project's billing report after the first month.
