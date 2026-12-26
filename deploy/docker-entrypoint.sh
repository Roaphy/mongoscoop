#!/bin/sh
# Copyright 2026 Ahmed Habeeb
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# Copy the read-only /etc/mongoscoop/config.json seed into the writable data
# folder on first start, then run mongoscoop with the writable copy.
set -eu
if [ -f /etc/mongoscoop/config.json ] && [ ! -f /var/lib/mongoscoop/config.json ]; then
    install -m 0600 /etc/mongoscoop/config.json /var/lib/mongoscoop/config.json
fi
exec /usr/local/bin/mongoscoop "$@"
