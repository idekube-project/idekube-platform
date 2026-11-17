# IDEKube

This project is the API server progream of a cloud native coding platform. It is a RESTful server built with Sanic that enables creation of WebIDE in a K8S cluster (e.g. [code-server](https://github.com/coder/code-server))

The api server is designed to be deployed on a K8S cluster but can also be run locally.

The frontend project is [here](https://github.com/idekube-project/idekube-platform)

## Introduction

### Features

The api server provides the following features:

- User management, including adding, deleting, and updating users. Users are divided into two groups: admin and normal users. Admin users can manage other users, templates and pods. Normal user can only manage their own pods.
- Template can be added and deleted by admin users and are shared within all users. Templates are used to create pods.
- Pod can be created, deleted, updated and listed by admin users and normal users. Pods are created from templates and are used to run WebIDE.
- Support two types of interaction: WebIDE and noVNC

## Get Started

### Requirements

This project is written in Python, with minimum version of 3.9 required. It also requires:

- Access to MongoDB instance
- Access to Kubernetes cluster

### Deploy locally

To run the api server locally, you need to install the dependencies first:

```shell
pip install -r requirements.txt
```

Then, you can run the api server with the following command:

```shell
python -m src serve
```

> You might need to set the environment variable `PYTHONPATH` to the directory of this project.

To apply custom configuration, see the `Configuration` section below.

### Deploy with Docker

To deploy the api server with Docker, you need to build the Docker image first:

```shell
docker build -t davidliyutong/idekube-apiserver:$(shell uname -m)-latest -f manifests/docker/Dockerfile .

```

Then, you can run the Docker image with the following command:

```shell
docker run -it --rm -p 8080:8080 davidliyutong/idekube-apiserver:$(shell uname -m)-latest
```

To apply custom configuration, see the `Configuration` section below.

### Deploy with Docker Compose

Modify the `manifests/docker/docker-compose.yml` file according to your configuration, then run the following command

```shell
cd manifests/docker
docker-compose up -d
```

To apply custom configuration, see the `Configuration` section below.

### Deploy with Kubernetes

First, create the `idekube` namespace:

```shell
kubectl create namespace idekube
```

Then, apply the `manifests/k8s/rbac.yaml` file:

```shell
kubectl apply -f manifests/k8s/rbac.yaml
```

You need to create 4 TLS certificate:

- TLS certificate for the api server
- TLS certificate for the frontend
- TLS certificate for the noVNC endpoint
- TLS certificate for the WebIDE endpoint

You can use `manifests/k8s/clusterissure.yaml` to create a cert-manager cluster issuer. Then, create the certificates with the help of `manifests/k8s/certificates.yaml`

Finally, modify the `manifests/k8s/deployment.yaml` according to your configuration and apply it:

```shell
kubectl apply -f manifests/k8s/deployment.yaml
```

## Configuration

The apiserver can be configured with environment variables, command line arguments or configuration files. The following
table lists all the parameters.

| Name                                | CLI                           | ENV                              | Description                                          | Default                                                |
| ----------------------------------- | ----------------------------- | -------------------------------- | ---------------------------------------------------- | ------------------------------------------------------ |
| Number of Workers                   | `--api.numWorkers`            | `IDEKUBE_API_NUMWORKERS`            | Number of workers to launch                          | `4`                                                    |
| API Host                            | `--api.host`                  | `IDEKUBE_API_HOST`                  | API Hostname                                         | `0.0.0.0`                                              |
| API Port                            | `--api.port`                  | `IDEKUBE_API_PORT`                  | Port for the API server, default                     | `8080`                                                 |
| API Access Log                      | `--api.accessLog`             | `IDEKUBE_API_ACCESSLOG`             | Boolean flag for logging API access, might slow down | `false`                                                |
| Database Host                       | `--db.host`                   | `IDEKUBE_DB_HOST`                   | Hostname of the mongodb server                       | `127.0.0.1`                                            |
| Database Port                       | `--db.port`                   | `IDEKUBE_DB_PORT`                   | Port of the mongodb server                           | `27017`                                                |
| Database Username                   | `--db.username`               | `IDEKUBE_DB_USERNAME`               | Username for the database                            | `idekube`                                                 |
| Database Password                   | `--db.password`               | `IDEKUBE_DB_PASSWORD`               | Password for the database                            | `idekube`                                                 |
| Database Name                       | `--db.database`               | `IDEKUBE_DB_DATABASE`               | Name of the database                                 | `idekube`                                                 |
| MQ Host                             | `--mq.host`                   | `IDEKUBE_MQ_HOST`                   | Hostname of the MQ server (not used)                 | `127.0.0.1`                                            |
| MQ Port                             | `--mq.port`                   | `IDEKUBE_MQ_PORT`                   | Port of the MQ server (not used)                     | `5672`                                                 |
| MQ Username                         | `--mq.username`               | `IDEKUBE_MQ_USERNAME`               | Username for the MQ server (not used)                | `idekube`                                                 |
| MQ Password                         | `--mq.password`               | `IDEKUBE_MQ_PASSWORD`               | Password for the MQ server (not used)                | `idekube`                                                 |

| MQ Exchange                         | `--mq.exchange`               | `IDEKUBE_MQ_EXCHANGE`               | Name of the MQ exchange (not used)                   | ``                                                     |
| Kubernetes Host                     | `--k8s.host`                  | `IDEKUBE_K8S_HOST`                  | Kubernetes Hostname                                  | `10.96.0.1`                                            |
| Kubernetes Port                     | `--k8s.port`                  | `IDEKUBE_K8S_PORT`                  | Kubernetes Port                                      | `6443`                                                 |
| Kubernetes CA certificate path      | `--k8s.caCert`                | `IDEKUBE_K8S_CACERT`                | Path of Kubernetes CA certificate                    | `/var/run/secrets/kubernetes.io/serviceaccount/ca.crt` |
| Kubernetes Token                    | `--k8s.token`                 | `IDEKUBE_K8S_TOKEN`                 | Kubernetes token                                     | `/var/run/secrets/kubernetes.io/serviceaccount/token`  |
| Kubernetes SSL Verification         | `--k8s.verifySSL`             | `IDEKUBE_K8S_VERIFYSSL`             | Boolean flag for Kubernetes SSL verification         | `false`                                                |
| Kubernetes Namespace                | `--k8s.namespace`             | `IDEKUBE_K8S_NAMESPACE`             | Kubernetes namespace                                 | `idekube`                                                 |
| Bootstrap Admin Username            | `--bootstrap.adminUsername`   | `IDEKUBE_BOOTSTRAP_ADMINUSERNAME`   | Default admin username                               | `admin`                                                |
| Bootstrap Admin Password            | `--bootstrap.adminPassword`   | `IDEKUBE_BOOTSTRAP_ADMINPASSWORD`   | Default admin password                               | `admin`                                                |
| Configuration Token Secret          | `--config.tokenSecret`        | `IDEKUBE_CONFIG_TOKENSECRET`        | Secret key for sign long-term token, must be strong  | `null`                                                 |
| Configuration Token Expiration Time | `--config.tokenExpireS`       | `IDEKUBE_CONFIG_TOKENEXPIRES`       | Expiration time for jwt token                        | `3600`                                                 |
| Configuration Workspace Hostname    | `--config.workspaceHostname`  | `IDEKUBE_CONFIG_WORKSPACEHOSTNAME`  | Hostname for the workspace ingress                   | `null`                                                 |
| Configuration Workspace TLS Secret  | `--config.workspaceTLSSecret` | `IDEKUBE_CONFIG_WORKSPACETLSSECRET` | Secret name for the workspace ingress tls            | `null`                                                 |
| Configuration USE OIDC              | `--config.useOIDC`            | `IDEKUBE_CONFIG_USEOIDC`            | Use OIDC or not                                      | `false`                                                |

The platform supports login via OpenID Connect. It is tested with [Authentik](https://goauthentik.io/) identity provider. Here are OIDC configurations if you want to use OIDC:

| Name                    | CLI                       | ENV                          | Description                                                                                                  | Default                         |
| ----------------------- | ------------------------- | ---------------------------- | ------------------------------------------------------------------------------------------------------------ | ------------------------------- |
| OIDC Name               | `--oidc.name`             | `IDEKUBE_OIDC_NAME`             | Name of the OIDC provider, usually the application name                                                      | `idekube`                          |
| OIDC Base URL           | `--oidc.baseURL`          | `IDEKUBE_OIDC_BASEURL`          | Base URL of the OIDC provider                                                                                | `https://authentik.example.com` |
| OIDC Authorization URL  | `--oidc.authorizationURL` | `IDEKUBE_OIDC_AUTHORIZATIONURL` | Authorization URL of the OIDC provider, defaults to `$IDEKUBE_OIDC_BASEURL/authorize/`                          | `null`                          |
| OIDC Token URL          | `--oidc.tokenURL`         | `IDEKUBE_OIDC_TOKENURL`         | Token URL of the OIDC provider, defaults to `$IDEKUBE_OIDC_BASEURL/token/`                                      | `null`                          |
| OIDC User Info URL      | `--oidc.userInfoURL`      | `IDEKUBE_OIDC_USERINFOURL`      | User Info URL of the OIDC provider, defaults to `$IDEKUBE_OIDC_BASEURL/userinfo/`                               | `null`                          |
| OIDC Logout URL         | `--oidc.logoutURL`        | `IDEKUBE_OIDC_LOGOUTURL`        | Logout URL of the OIDC provider defaults to `$IDEKUBE_OIDC_BASEURL/$IDEKUBE_OIDC_NAME/end-session/` (not used)     | `null`                          |
| OIDC JWKS URL           | `--oidc.jwksURL`          | `IDEKUBE_OIDC_JWKSURL`          | JWKS URL of the OIDC provider, defaults to `$IDEKUBE_OIDC_BASEURL/$IDEKUBE_OIDC_NAME/jwks/` (not used)             | `null`                          |
| OIDC Frontend Login URL | `--oidc.frontendLoginURL` | `IDEKUBE_OIDC_FRONTENDLOGINURL` | Frontend URL of the Application, used to pass `token` and `refresh_token` as URL params to frontend          | `null`                          |
| OIDC Client ID          | `--oidc.clientID`         | `IDEKUBE_OIDC_CLIENTID`         | Client ID of the Application                                                                                 | `null`                          |
| OIDC Client Secret      | `--oidc.clientSecret`     | `IDEKUBE_OIDC_CLIENTSECRET`     | Client Secret of the Application                                                                             | `null`                          |
| OIDC Redirect URL       | `--oidc.redirectURL`      | `IDEKUBE_OIDC_REDIRECTURL`      | Redirect URL of the Application, where the authorization happens e.g. `$HOST/v1/auth/oidc/authorize`         | `null`                          |
| OIDC Scope              | `--oidc.scope`            | `IDEKUBE_OIDC_SCOPE`            | Scopes of the OIDC provider, seperated by delimiter                                                          | `openid`                        |
| OIDC Scope Delimiter    | `--oidc.scopeDelimiter`   | `IDEKUBE_OIDC_SCOPEDELIMITER`   | Scope Delimiter of the OIDC provider                                                                         | `+`                             |
| OIDC Response Type      | `--oidc.responseType`     | `IDEKUBE_OIDC_RESPONSETYPE`     | Response Type of the OIDC provider                                                                           | `code`                          |
| OIDC Grant Type         | `--oidc.grantType`        | `IDEKUBE_OIDC_GRANTTYPE`        | Grant Type of the OIDC provider                                                                              | `authorization_code`            |
| OIDC User Filter        | `--oidc.userFilter`       | `IDEKUBE_OIDC_USERFILTER`       | User Filter of the OIDC provider, should be mongodb-like query, e.g. `{"$and": [{"organize.id": "26000"}]}`  | `{}`                            |
| OIDC User Info Path     | `--oidc.userInfoPath`     | `IDEKUBE_OIDC_USERINFOPATH`     | User Info Path of the OIDC provider, should be jsonpath of user information in the response of User Info URL | `$`                             |
| OIDC Username Path      | `--oidc.usernamePath`     | `IDEKUBE_OIDC_USERNAMEPATH`     | Username Path of the OIDC provider, should be jsonpath of username string in user information                | `preferred_username`            |
| OIDC Email Path         | `--oidc.emailPath`        | `IDEKUBE_OIDC_EMAILPATH`        | Email Path of the OIDC provider, should be jsonpath of email string in user information                      | `email`                         |

## TODO

- migration mechanism
- Audit
- LDAP
- ~~OIDC~~
- ~~Find Out why shutdown print error message~~
- ~~Frontend~~
- ~~CLI client~~
- ~~Quota~~
- ~~Pod AutoStop (Timers)~~
- ~~Error Recovery~~
- ~~Graceful Shutdown~~
- ~~Client library~~
- ~~Comments~~
- ~~Documentation about deploy~~
- ~~K8S manifests~~
- ~~LogLevel~~
- ~~Pod / User Handlers (CheckLogic)~~
- ~~Pod KeepAlive~~
- ~~Basic Auth~~
- ~~Check Logic~~
- ~~Pod Management~~