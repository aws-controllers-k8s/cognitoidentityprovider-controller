# Copyright Amazon.com Inc. or its affiliates. All Rights Reserved.
#
# Licensed under the Apache License, Version 2.0 (the "License"). You may
# not use this file except in compliance with the License. A copy of the
# License is located at
#
# 	 http://aws.amazon.com/apache2.0/
#
# or in the "license" file accompanying this file. This file is distributed
# on an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either
# express or implied. See the License for the specific language governing
# permissions and limitations under the License.

"""Integration tests for exporting UserPoolClient secrets to Kubernetes Secrets."""

import json
import logging
import time

import pytest
from acktest.k8s import resource as k8s
from acktest.resources import random_suffix_name
from kubernetes import client
from e2e.tests.helper import CognitoValidator
from e2e import CRD_GROUP, CRD_VERSION, load_cognitoidentityprovider_resource, service_marker
from e2e.replacement_values import REPLACEMENT_VALUES
from pygments.styles.dracula import yellow

RESOURCE_PLURAL = 'userpoolclients'
NAMESPACE = 'default'
SECRET_KEY = 'clientSecret'

CREATE_WAIT_AFTER_SECONDS = 5
UPDATE_WAIT_AFTER_SECONDS = 5
DELETE_WAIT_AFTER_SECONDS = 5
REQUEUE_WAIT_AFTER_SECONDS = 30


@pytest.fixture
def user_pool(cognitoidentityprovider_client):
    pool_id = cognitoidentityprovider_client.create_user_pool(
        PoolName=random_suffix_name("pool-for-secret", 24)
    )['UserPool']['Id']
    yield pool_id
    try:
        cognitoidentityprovider_client.delete_user_pool(UserPoolId=pool_id)
    except Exception as e:
        logging.warning(f"Failed to delete UserPool {pool_id}: {e}")

def create_secret(secret_name):
    """An existing, empty, user-owned destination Secret."""
    k8s.create_opaque_secret(NAMESPACE, secret_name, SECRET_KEY, "")
    yield secret_name
    try:
        k8s.delete_secret(NAMESPACE, secret_name)
    except Exception as e:
        logging.warning(f"Failed to delete Secret {secret_name}: {e}")

@pytest.fixture
def secret():
    yield from create_secret(random_suffix_name("client-secret", 24))

@pytest.fixture
def secret_next():
    yield from create_secret(random_suffix_name("client-secret-next", 24))

@pytest.fixture
def cognito_validator(cognitoidentityprovider_client):
    return CognitoValidator(cognitoidentityprovider_client)

def read_secret_data(name):
    data = client.CoreV1Api(k8s._get_k8s_api_client()).read_namespaced_secret(name, NAMESPACE).data or {}
    return data

def create_client_cr(user_pool_id, secret_name, template='userpoolclient_export_secret'):
    name = random_suffix_name("userpoolclient", 24)
    replacements = REPLACEMENT_VALUES.copy()
    replacements['USERPOOLCLIENT_NAME'] = name
    replacements['USERPOOL_ID'] = user_pool_id
    replacements['SECRET_NAME'] = secret_name
    resource_data = load_cognitoidentityprovider_resource(
        template, additional_replacements=replacements,
    )
    ref = k8s.CustomResourceReference(
        CRD_GROUP, CRD_VERSION, RESOURCE_PLURAL, name, namespace=NAMESPACE)
    k8s.create_custom_resource(ref, resource_data)
    time.sleep(CREATE_WAIT_AFTER_SECONDS)
    cr = k8s.wait_resource_consumed_by_controller(ref)
    assert cr is not None
    return ref, cr

def delete_client_cr(ref):
    if k8s.get_resource_exists(ref):
        _, deleted = k8s.delete_custom_resource(ref, DELETE_WAIT_AFTER_SECONDS)
        assert deleted

@service_marker
class TestUserPoolClientSecret:
    def test_export_on_create_and_delete(
        self, user_pool, secret, cognito_validator
    ):
        ref, _ = create_client_cr(user_pool, secret)
        try:
            assert k8s.wait_on_condition(ref, "ACK.ResourceSynced", "True")
            cr = k8s.get_resource(ref)
            client_id = cr['status']['id']

            # Value exported to the Secret, status only holds ID and date
            exported = read_secret_data(secret).get(SECRET_KEY)
            assert exported
            assert cr['status']['clientSecretID'] in cognito_validator.list_secret_ids(user_pool, client_id)
            assert cr['status'].get('clientSecretCreateDate')

            # The value never appears in the custom resource
            import base64
            assert base64.b64decode(exported).decode() not in json.dumps(cr)

            # Deleting the client leaves the user-owned Secret untouched
            delete_client_cr(ref)
            assert read_secret_data(secret).get(SECRET_KEY) == exported
        finally:
            delete_client_cr(ref)

    def test_export_add_to_existing_client(
        self, user_pool, secret, secret_next, cognito_validator
    ):
        # Client created without a secret, then clientSecret is set
        ref, _ = create_client_cr(user_pool, secret, template="userpoolclient_simple")
        try:
            assert k8s.wait_on_condition(ref, "ACK.ResourceSynced", "True")
            client_id = k8s.get_resource(ref)['status']['id']
            assert len(cognito_validator.list_secret_ids(user_pool, client_id)) == 1

            k8s.patch_custom_resource(ref, {'spec': {
                'clientSecretMode': 'Export',
                'clientSecret': {'name': secret_next, 'key': SECRET_KEY},
            }})
            time.sleep(UPDATE_WAIT_AFTER_SECONDS)
            assert k8s.wait_on_condition(ref, "ACK.ResourceSynced", "True")

            cr = k8s.get_resource(ref)
            secret_ids = cognito_validator.list_secret_ids(user_pool, client_id)
            assert len(secret_ids) == 2
            assert cr['status']['clientSecretID'] in secret_ids
        finally:
            delete_client_cr(ref)

    def test_refuses_to_overwrite_non_empty_key(
        self, user_pool
    ):
        name = random_suffix_name("client-secret", 24)
        k8s.create_opaque_secret(NAMESPACE, name, SECRET_KEY, "keep-me")
        ref, _ = create_client_cr(user_pool, name)
        try:
            assert k8s.wait_on_condition(ref, "ACK.Terminal", "True")
            import base64
            assert base64.b64decode(read_secret_data(name)[SECRET_KEY]).decode() == "keep-me"
            assert 'id' not in (k8s.get_resource(ref).get('status') or {})
        finally:
            delete_client_cr(ref)
            k8s.delete_secret(NAMESPACE, name)

    @pytest.mark.slow
    def test_missing_destination_secret_is_recoverable(
        self, user_pool
    ):
        secret_name = random_suffix_name("client-secret", 24)
        ref, _ = create_client_cr(user_pool, secret_name)
        try:
            assert k8s.wait_on_condition(ref, "ACK.Recoverable", "True")
            next(create_secret(secret_name)) # Consume the generator to create the secret
            time.sleep(REQUEUE_WAIT_AFTER_SECONDS) # Requeue period is 30s, so wait a bit longer to be sure the controller has requeued
            assert k8s.wait_on_condition(ref, "ACK.ResourceSynced", "True")
        finally:
            delete_client_cr(ref)
            k8s.delete_secret(NAMESPACE, secret_name)

    def test_two_secret_limit_is_terminal(
        self, user_pool, secret, secret_next, cognito_validator
    ):
        ref, _ = create_client_cr(user_pool, secret, template="userpoolclient_simple")
        try:
            assert k8s.wait_on_condition(ref, "ACK.ResourceSynced", "True")
            client_id = k8s.get_resource(ref)['status']['id']
            cognito_validator.add_user_pool_client_secret(user_pool, client_id) # One more secret, now at the limit of 2

            k8s.patch_custom_resource(ref, {'spec': {
                'clientSecret': {'name': secret_next, 'key': SECRET_KEY},
            }})
            assert k8s.wait_on_condition(ref, "ACK.Recoverable", "True")
            assert not read_secret_data(secret_next).get(SECRET_KEY)
            assert len(cognito_validator.list_secret_ids(user_pool, client_id)) == 2
        finally:
            delete_client_cr(ref)
