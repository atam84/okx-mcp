# Count Samples

Count the elements of a JSON array supplied by the user. Each top-level element counts once, including null, an object or a nested array. An empty array yields zero. Missing or null arrays are invalid.

Example data: `{"samples":[1,null,[2,3]]}`

Expected result: `{"count":3}`

This example needs no network access, credentials or account data. It does not inspect the elements or validate their quality.
