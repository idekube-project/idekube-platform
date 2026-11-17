#!/bin/bash

echo -n "" > /etc/nginx/conf.d/env.variable

# Configure backend URL
if ! [ -z "$IDEKUBE_BACKEND_URL" ]; then
    echo "IDEKUBE_BACKEND_URL is set to '$IDEKUBE_BACKEND_URL'"
else
    echo "IDEKUBE_BACKEND_URL is not set"
    exit 1
fi
echo "set \$IDEKUBE_BACKEND_URL $IDEKUBE_BACKEND_URL ;" >> /etc/nginx/conf.d/env.variable

# Configure DNS resolver
if ! [ -z "$IDEKUBE_DNS_RESOLVER" ]; then
    echo "IDEKUBE_DNS_RESOLVER is set to '$IDEKUBE_DNS_RESOLVER'"
else
    echo "IDEKUBE_DNS_RESOLVER is not set, set to 10.43.0.10"
    IDEKUBE_DNS_RESOLVER="10.43.0.10"
fi
sed -i "s/\${IDEKUBE_DNS_RESOLVER}/$IDEKUBE_DNS_RESOLVER/g" /etc/nginx/nginx.conf

echo "-------- /etc/nginx/nginx.conf --------"
cat /etc/nginx/nginx.conf
echo "---------------------------------------"

nginx -g 'daemon off;'